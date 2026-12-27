package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/tui"
)

// Set with -ldflags "-X main.version=...".
var version = ""

type app struct {
	configPath string
	dataDir    string
	svc        *core.Service
}

func newRoot() *cobra.Command {
	a := &app{}
	root := &cobra.Command{
		Use:           "labrunner-ng",
		Short:         "Birdy Lab: run and manage Birdy-ng labs",
		Long:          "Birdy Lab: run and manage Birdy-ng labs. Without a command it opens the terminal UI.",
		Version:       buildVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	motion := root.Flags().String("motion", "full", "animations of the terminal UI: full, reduced or off")
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if err := tui.SetMotion(*motion); err != nil {
			return err
		}
		if !interactive() {
			return cmd.Help()
		}
		return a.loaded(func(cmd *cobra.Command, _ []string) error {
			return tui.Run(cmd.Context(), a.svc)
		})(cmd, args)
	}
	root.PersistentFlags().StringVar(&a.configPath, "config", "", "configuration file (default ~/.config/labrunner-ng/config.yml)")
	root.PersistentFlags().StringVar(&a.dataDir, "data-dir", "", "folder for built-in lab files (default ~/.local/share/labrunner-ng)")
	root.AddGroup(
		&cobra.Group{ID: "run", Title: "Run labs:"},
		&cobra.Group{ID: "manage", Title: "Manage labs:"},
	)
	root.AddCommand(a.runCommands()...)
	root.AddCommand(a.manageCommands()...)
	return root
}

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}

func (a *app) paths() error {
	var err error
	if a.configPath == "" {
		if a.configPath, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	if a.dataDir == "" {
		if a.dataDir, err = core.DefaultDataDir(); err != nil {
			return err
		}
	}
	if a.configPath, err = filepath.Abs(a.configPath); err != nil {
		return err
	}
	a.dataDir, err = filepath.Abs(a.dataDir)
	return err
}

type runFunc func(cmd *cobra.Command, args []string) error

// loaded opens the service first. Commands that repair a broken configuration
// must not use it.
func (a *app) loaded(f runFunc) runFunc {
	return func(cmd *cobra.Command, args []string) error {
		if err := a.paths(); err != nil {
			return err
		}
		svc, err := core.New(a.configPath, a.dataDir)
		if err != nil {
			return err
		}
		a.svc = svc
		return f(cmd, args)
	}
}

func (a *app) completeLab(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 || a.loaded(func(*cobra.Command, []string) error { return nil })(cmd, args) != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, lab := range a.svc.Labs(false) {
		out = append(out, lab.ID+"\t"+lab.Label)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

func confirm(cmd *cobra.Command, question string, yes bool) error {
	if yes {
		return nil
	}
	if !interactive() {
		return fmt.Errorf("%s Confirm with --yes", question)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s [y/N] ", question)
	var answer string
	_, _ = fmt.Fscanln(cmd.InOrStdin(), &answer)
	if a := strings.ToLower(answer); a != "y" && a != "yes" {
		return errors.New("cancelled")
	}
	return nil
}

func parseEnv(pairs []string) (map[string]string, error) {
	env := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid variable %q, expected NAME=VALUE", p)
		}
		env[k] = v
	}
	return env, nil
}
