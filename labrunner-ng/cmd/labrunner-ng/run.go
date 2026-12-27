package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/engine"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/runner"
)

const statusTimeout = 10 * time.Second

func (a *app) runCommands() []*cobra.Command {
	cmds := []*cobra.Command{
		a.actionCommand("up", "Start a lab"),
		a.downCommand(),
		a.actionCommand("restart", "Restart the containers of a lab"),
		a.actionCommand("build", "Build the images of a lab"),
		a.actionCommand("rebuild", "Stop, build and start a lab"),
		a.customCommand(),
		a.statusCommand(),
		a.logsCommand(),
	}
	for _, c := range cmds {
		c.GroupID = "run"
	}
	return cmds
}

type actionFlags struct {
	env    []string
	yes    bool
	dryRun bool
}

func (f *actionFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringArrayVarP(&f.env, "env", "e", nil, "set a variable for this run, NAME=VALUE (repeatable)")
	cmd.Flags().BoolVarP(&f.yes, "yes", "y", false, "do not ask before deleting volumes")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "print the commands without running them")
}

func (a *app) actionCommand(name, short string) *cobra.Command {
	var flags actionFlags
	cmd := &cobra.Command{
		Use:               name + " LAB",
		Short:             short,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			return a.execute(cmd, core.Request{Lab: args[0], Action: name}, flags)
		}),
	}
	flags.register(cmd)
	return cmd
}

func (a *app) downCommand() *cobra.Command {
	var flags actionFlags
	var volumes bool
	cmd := &cobra.Command{
		Use:               "down LAB",
		Short:             "Stop a lab and remove its containers",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			req := core.Request{Lab: args[0], Action: "down"}
			if volumes {
				req.Args = []string{"--volumes"}
			}
			return a.execute(cmd, req, flags)
		}),
	}
	flags.register(cmd)
	cmd.Flags().BoolVar(&volumes, "volumes", false, "also delete the lab's volumes and all data in them")
	return cmd
}

func (a *app) customCommand() *cobra.Command {
	var flags actionFlags
	cmd := &cobra.Command{
		Use:               "run LAB ACTION [-- ARGS...]",
		Short:             "Run any action defined for a lab",
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			return a.execute(cmd, core.Request{Lab: args[0], Action: args[1], Args: args[2:]}, flags)
		}),
	}
	flags.register(cmd)
	return cmd
}

func (a *app) logsCommand() *cobra.Command {
	var follow bool
	var tail string
	cmd := &cobra.Command{
		Use:               "logs LAB [SERVICE...]",
		Short:             "Show the logs of a lab",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			req := core.Request{Lab: args[0], Action: "logs"}
			if follow {
				req.Args = append(req.Args, "--follow")
			}
			if tail != "" {
				if _, err := strconv.ParseUint(tail, 10, 32); err != nil && tail != "all" {
					return errors.New("--tail needs a number or all")
				}
				req.Args = append(req.Args, "--tail", tail)
			}
			req.Args = append(req.Args, args[1:]...)
			req.Attach = interactive()
			return a.svc.Run(cmd.Context(), req, func(ev runner.Event) {
				if ev.Kind == runner.StepOutput {
					fmt.Fprintln(cmd.OutOrStdout(), ev.Text)
				}
			})
		}),
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new lines")
	cmd.Flags().StringVar(&tail, "tail", "", "number of lines per container, or all")
	return cmd
}

func (a *app) execute(cmd *cobra.Command, req core.Request, flags actionFlags) error {
	env, err := parseEnv(flags.env)
	if err != nil {
		return err
	}
	req.Env = env
	req.Attach = interactive()
	if flags.dryRun {
		return a.printPlan(cmd, req)
	}
	if a.svc.RemovesVolumes(req) {
		question := fmt.Sprintf("This deletes the volumes of %s with all data in them.", req.Lab)
		if err := confirm(cmd, question, flags.yes); err != nil {
			return err
		}
	}
	out := cmd.ErrOrStderr()
	return a.svc.Run(cmd.Context(), req, func(ev runner.Event) {
		switch ev.Kind {
		case runner.StepStarted:
			fmt.Fprintf(out, "==> [%d/%d] %s\n", ev.Index, ev.Total, ev.Name)
			if ev.Text != "" {
				fmt.Fprintf(out, "    $ %s\n", ev.Text)
			}
		case runner.StepOutput:
			fmt.Fprintf(out, "    %s\n", ev.Text)
		case runner.StepFinished:
			if ev.Err == nil {
				fmt.Fprintf(out, "    done in %.1fs\n", ev.Elapsed.Seconds())
			}
		}
	})
}

func (a *app) printPlan(cmd *cobra.Command, req core.Request) error {
	steps, err := a.svc.Plan(req)
	if err != nil {
		return err
	}
	for _, s := range steps {
		if s.Func != nil {
			fmt.Fprintf(cmd.OutOrStdout(), "# %s: prepare the Birdy-ng binary\n", s.Name)
			continue
		}
		fmt.Fprintf(cmd.OutOrStdout(), "# %s\ncd %s\n%s\n", s.Name, s.Command.Dir, s.Command.Display)
	}
	return nil
}

type labStatus struct {
	Lab    string `json:"lab"`
	Label  string `json:"label"`
	Engine string `json:"engine"`
	engine.Status
}

func (a *app) statusCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:               "status [LAB]",
		Short:             "Show all labs, or the containers of one lab",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			labs := a.svc.Labs(false)
			if len(args) == 1 {
				lab, err := a.svc.Lab(args[0])
				if err != nil {
					return err
				}
				labs = []config.Lab{lab}
			}
			result := a.collect(cmd.Context(), labs)
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(result)
			}
			if len(args) == 1 {
				return printContainers(out, result[0])
			}
			return printLabs(out, result)
		}),
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func (a *app) collect(ctx context.Context, labs []config.Lab) []labStatus {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	result := make([]labStatus, len(labs))
	var wg sync.WaitGroup
	for i, lab := range labs {
		wg.Go(func() {
			st, err := a.svc.Status(ctx, lab.ID)
			if err != nil {
				st = engine.Status{State: engine.StateUnknown, Error: err.Error()}
			}
			result[i] = labStatus{Lab: lab.ID, Label: lab.Label, Engine: engineName(lab), Status: st}
		})
	}
	wg.Wait()
	return result
}

func engineName(lab config.Lab) string {
	if lab.Context == "" {
		return lab.Engine
	}
	return lab.Engine + ":" + lab.Context
}

func printLabs(out io.Writer, labs []labStatus) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "LAB\tSTATE\tCONTAINERS\tENGINE\tLABEL")
	for _, l := range labs {
		count := fmt.Sprintf("%d/%d", l.Running, l.Total)
		if l.Error != "" {
			count = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", l.Lab, l.State, count, l.Engine, l.Label)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	var seen []string
	for _, l := range labs {
		if l.Error != "" && !slices.Contains(seen, l.Error) {
			seen = append(seen, l.Error)
			fmt.Fprintf(out, "\n%s: %s\n", l.Engine, l.Error)
		}
	}
	return nil
}

func printContainers(out io.Writer, l labStatus) error {
	if l.Error != "" {
		return errors.New(l.Error)
	}
	fmt.Fprintf(out, "%s (%s): %s, %d of %d containers running\n", l.Label, l.Engine, l.State, l.Running, l.Total)
	if l.Total == 0 {
		return nil
	}
	fmt.Fprintln(out)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SERVICE\tSTATUS\tPORTS\tIMAGE")
	for _, c := range l.Containers {
		image, _, _ := strings.Cut(c.Image, "@")
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", c.Service, c.Status, strings.Join(c.Ports, ", "), image)
	}
	return w.Flush()
}
