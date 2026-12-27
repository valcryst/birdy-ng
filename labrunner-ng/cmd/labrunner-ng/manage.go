package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/valcryst/birdy-ng/labrunner-ng/internal/config"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/core"
	"github.com/valcryst/birdy-ng/labrunner-ng/internal/editor"
)

func (a *app) manageCommands() []*cobra.Command {
	cmds := []*cobra.Command{
		a.listCommand(), a.showCommand(), a.newCommand(), a.topologyCommand(), a.addCommand(), a.editCommand(),
		a.removeCommand(), a.restoreCommand(), a.discoverCommand(),
		a.importCommand(), a.birdyCommand(), a.dumpCommand(), a.configCommand(),
	}
	for _, c := range cmds {
		c.GroupID = "manage"
	}
	return cmds
}

func (a *app) listCommand() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List labs without asking the engine",
		Args:  cobra.NoArgs,
		RunE: a.loaded(func(cmd *cobra.Command, _ []string) error {
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "LAB\tTYPE\tENGINE\tLABEL")
			for _, lab := range a.svc.Labs(all) {
				kind := "own"
				if lab.Builtin {
					kind = "built-in"
				}
				if lab.Hidden {
					kind += ", hidden"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", lab.ID, kind, engineName(lab), lab.Label)
			}
			return w.Flush()
		}),
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, "include removed built-in labs")
	return cmd
}

func (a *app) showCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "show LAB",
		Short:             "Print the complete definition of a lab",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			lab, err := a.svc.Lab(args[0])
			if err != nil {
				return err
			}
			data, err := config.MarshalLab(lab)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "# files: %s\n%s", a.svc.Root(lab), data)
			return nil
		}),
	}
}

func (a *app) addCommand() *cobra.Command {
	var id, label, root, engineFlag, contextFlag, project string
	var env []string
	cmd := &cobra.Command{
		Use:   "add FOLDER | COMPOSE_FILE...",
		Short: "Add a lab from existing Compose files",
		Long: "Add a lab from existing Compose files. Several files are stacked in the given order.\n" +
			"A folder must contain exactly one Compose file, otherwise the candidates are listed.",
		Args: cobra.MinimumNArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			files, err := a.composeFiles(args)
			if err != nil {
				return err
			}
			lab, err := a.svc.FromCompose(files, root)
			if err != nil {
				return err
			}
			if lab.Env, err = parseEnv(env); err != nil {
				return err
			}
			lab.Label, lab.Engine, lab.Context = label, engineFlag, contextFlag
			if contextFlag != "" && engineFlag == "" {
				lab.Engine = config.EngineDocker
			}
			if id != "" {
				lab.ID = id
			}
			if project != "" {
				lab.Project = project
			}
			if err := a.svc.AddLabs(lab); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added %s (project %s)\n", lab.ID, lab.Project)
			return nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&id, "id", "", "lab id (default: Compose project name)")
	f.StringVar(&label, "label", "", "display name")
	f.StringVar(&root, "root", "", "folder that relative paths refer to (default: folder of the first file)")
	f.StringVar(&engineFlag, "engine", "", "docker or podman")
	f.StringVar(&contextFlag, "context", "", "Docker context or Podman connection")
	f.StringVar(&project, "project", "", "Compose project name")
	f.StringArrayVarP(&env, "env", "e", nil, "variable for all actions, NAME=VALUE (repeatable)")
	return cmd
}

func (a *app) composeFiles(args []string) ([]string, error) {
	info, err := os.Stat(args[0])
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return args, nil
	}
	if len(args) > 1 {
		return nil, errors.New("give either one folder or Compose files")
	}
	found, err := a.svc.Discover(args[0])
	if err != nil {
		return nil, err
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no Compose file found in %s", args[0])
	case 1:
		return []string{found[0].Path}, nil
	}
	var b strings.Builder
	for _, c := range found {
		fmt.Fprintf(&b, "\n  %s", c.Path)
	}
	return nil, fmt.Errorf("several Compose files found, name the ones to use:%s", b.String())
}

func (a *app) discoverCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "discover [FOLDER]",
		Short: "Find Compose files in a folder",
		Args:  cobra.MaximumNArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			found, err := a.svc.Discover(dir)
			if err != nil {
				return err
			}
			for _, c := range found {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\n    services: %s\n", c.Path, strings.Join(c.Services, ", "))
			}
			return nil
		}),
	}
}

func (a *app) editCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "edit LAB",
		Short:             "Edit a lab definition in $EDITOR",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			lab, err := a.svc.Lab(args[0])
			if err != nil {
				return err
			}
			data, err := config.MarshalLab(lab)
			if err != nil {
				return err
			}
			return editLoop(cmd, data, func(edited []byte) error {
				changed, err := config.UnmarshalLab(edited, lab.ID, lab.Builtin)
				if err != nil {
					return err
				}
				return a.svc.UpdateLab(changed)
			})
		}),
	}
}

func (a *app) removeCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "remove LAB",
		Short:             "Remove a lab from the list, files and containers stay",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeLab,
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			if err := a.svc.RemoveLab(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed %s\n", args[0])
			return nil
		}),
	}
}

func (a *app) restoreCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "restore LAB",
		Short: "Reset a built-in lab to its shipped state",
		Args:  cobra.ExactArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			question := fmt.Sprintf("Reset settings and files of %s? Changed files are kept as .bak.", args[0])
			if err := confirm(cmd, question, yes); err != nil {
				return err
			}
			if err := a.svc.RestoreLab(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Restored %s\n", args[0])
			return nil
		}),
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask")
	return cmd
}

func (a *app) importCommand() *cobra.Command {
	var only []string
	cmd := &cobra.Command{
		Use:   "import LABRUNNER_YML",
		Short: "Import labs from the old labrunner",
		Args:  cobra.ExactArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			added, notes, err := a.svc.ImportLegacy(args[0], only)
			if err != nil {
				return err
			}
			for _, lab := range added {
				fmt.Fprintf(cmd.OutOrStdout(), "Imported %s\n", lab.ID)
			}
			for _, n := range notes {
				fmt.Fprintln(cmd.ErrOrStderr(), "Note:", n)
			}
			return nil
		}),
	}
	cmd.Flags().StringSliceVar(&only, "lab", nil, "import only this lab (repeatable)")
	return cmd
}

func (a *app) birdyCommand() *cobra.Command {
	var b config.Birdy
	var labID string
	cmd := &cobra.Command{
		Use:   "birdy",
		Short: "Show or set where labs get Birdy-ng from",
		Args:  cobra.NoArgs,
		RunE: a.loaded(func(cmd *cobra.Command, _ []string) error {
			switch {
			case b.Source != "":
				b.Mode = config.BirdySource
			case b.Binary != "":
				b.Mode = config.BirdyBinary
			case b.Image != "":
				b.Mode = config.BirdyImage
			}
			if b.Mode != "" {
				if err := a.svc.SetBirdy(labID, b); err != nil {
					return err
				}
			}
			var lab *config.Lab
			if labID != "" {
				l, err := a.svc.Lab(labID)
				if err != nil {
					return err
				}
				lab = &l
			}
			current := a.svc.Birdy(lab)
			out := cmd.OutOrStdout()
			switch current.Mode {
			case config.BirdySource:
				fmt.Fprintln(out, "source:", current.Source)
			case config.BirdyBinary:
				fmt.Fprintln(out, "binary:", current.Binary)
			case config.BirdyImage:
				fmt.Fprintln(out, "image:", current.Image)
			default:
				fmt.Fprintln(out, "not configured, use --source, --binary or --image")
			}
			return nil
		}),
	}
	f := cmd.Flags()
	f.StringVar(&b.Source, "source", "", "Birdy-ng source folder, built with the local Go toolchain")
	f.StringVar(&b.Binary, "binary", "", "Birdy-ng Linux binary")
	f.StringVar(&b.Image, "image", "", "container image that contains Birdy-ng")
	f.StringVar(&labID, "lab", "", "only for this lab")
	cmd.MarkFlagsMutuallyExclusive("source", "binary", "image")
	return cmd
}

func (a *app) dumpCommand() *cobra.Command {
	var download bool
	cmd := &cobra.Command{
		Use:   "dump [FILE]",
		Short: "Show, set or download the RIPE RIS dump for labs with recorded routes",
		Long: "Show, set or download the RIPE RIS dump for labs with recorded routes.\n" +
			"Without one, the first build of such a lab downloads it.",
		Args: cobra.MaximumNArgs(1),
		RunE: a.loaded(func(cmd *cobra.Command, args []string) error {
			switch {
			case download && len(args) > 0:
				return errors.New("use either FILE or --download")
			case download:
				log := func(line string) { fmt.Fprintln(cmd.ErrOrStderr(), line) }
				if _, err := a.svc.DownloadDump(cmd.Context(), log); err != nil {
					return err
				}
			case len(args) > 0:
				if err := a.svc.SetDump(args[0]); err != nil {
					return err
				}
			}
			current := a.svc.Dump()
			if current == "" {
				current = "not configured, the first build of a lab that needs it downloads one"
			}
			fmt.Fprintln(cmd.OutOrStdout(), current)
			return nil
		}),
	}
	cmd.Flags().BoolVar(&download, "download", false, "download the dump the built-in labs are made for (about 330 MB)")
	return cmd
}

func (a *app) configCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Locate, check or edit the configuration file"}
	cmd.AddCommand(
		&cobra.Command{
			Use: "path", Short: "Print the path of the configuration file", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				if err := a.paths(); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), a.configPath)
				return nil
			},
		},
		&cobra.Command{
			Use: "check", Short: "Validate the configuration file", Args: cobra.NoArgs,
			RunE: a.loaded(func(cmd *cobra.Command, _ []string) error {
				fmt.Fprintln(cmd.OutOrStdout(), "OK:", a.configPath)
				return nil
			}),
		},
		&cobra.Command{
			Use: "edit", Short: "Edit the configuration file in $EDITOR", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				if err := a.paths(); err != nil {
					return err
				}
				data, err := os.ReadFile(a.configPath)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				return editLoop(cmd, data, func(edited []byte) error {
					return core.ReplaceConfig(a.configPath, edited)
				})
			},
		},
	)
	return cmd
}

// editLoop reopens the editor on invalid input instead of discarding it.
func editLoop(cmd *cobra.Command, data []byte, save func([]byte) error) error {
	editor := editor.Command()
	if editor == nil {
		return errors.New("no editor found, set $EDITOR")
	}
	dir, err := os.MkdirTemp("", "labrunner-ng-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "edit.yml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	for {
		run := exec.CommandContext(cmd.Context(), editor[0], append(editor[1:], path)...)
		run.Stdin, run.Stdout, run.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := run.Run(); err != nil {
			return fmt.Errorf("editor: %w", err)
		}
		edited, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(edited) == string(data) {
			fmt.Fprintln(cmd.OutOrStdout(), "No changes")
			return nil
		}
		err = save(edited)
		if err == nil {
			fmt.Fprintln(cmd.OutOrStdout(), "Saved")
			return nil
		}
		if !interactive() {
			return err
		}
		fmt.Fprintln(cmd.ErrOrStderr(), "Error:", err)
		if confirm(cmd, "Edit again?", false) != nil {
			return errors.New("changes discarded")
		}
	}
}
