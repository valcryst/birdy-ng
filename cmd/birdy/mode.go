package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/valcryst/birdy-ng/internal/render"
	"github.com/valcryst/birdy-ng/internal/renderinput"
	"github.com/valcryst/birdy-ng/internal/store"
)

type modeSwitchOptions struct {
	root     string
	birdConf string
	in       io.Reader
	out      io.Writer
	// skipPrompt bypasses the type-back confirmation that guards a full
	// replacement.
	skipPrompt bool
}

// cmdConfigMode is the only switch between config modes after "birdy init"; the
// web UI shows the mode but offers no switch.
func cmdConfigMode(args []string) error {
	target := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("config-mode", flag.ExitOnError)
	dbPath := fs.String("db", defaultDBPath, "path to birdy's SQLite database")
	root := fs.String("root", "/", "directory absolute include paths are anchored at, the anchor of the config tree")
	birdConf := fs.String("bird-conf", defaultConfigDir+"/bird.conf", "path to the config entry file")
	skipPrompt := fs.Bool("yes", false, "switch without the interactive confirmation (for scripts)")
	fs.Parse(args)

	st, err := openInstallDatabase(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	opts := modeSwitchOptions{root: *root, birdConf: *birdConf, in: os.Stdin, out: os.Stdout, skipPrompt: *skipPrompt}
	if target == "" {
		return printConfigMode(st)
	}
	release, err := st.LockConfigOperation()
	if err != nil {
		return fmt.Errorf("config-mode: cannot switch while another config operation is in progress: %w", err)
	}
	defer release()
	switch target {
	case store.ConfigModeAdaptive:
		return switchToAdaptiveMode(st, opts)
	case store.ConfigModeNative:
		return switchToNativeMode(st, opts)
	default:
		return fmt.Errorf("config-mode: unknown mode %q (want adaptive or native)", target)
	}
}

// The server handles staged restores on restart. Replacing the database here
// could leave a running server on the old inode and bypass its config lock.
func openInstallDatabase(path string) (*store.Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("config-mode: open database: %w", err)
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("config-mode: open database: %w", err)
	}
	return st, nil
}

func storedSettings(st *store.Store) (store.Settings, error) {
	settings, ok, err := st.GetSettings()
	if err != nil {
		return store.Settings{}, fmt.Errorf("config-mode: read settings: %w", err)
	}
	if !ok {
		return store.Settings{}, fmt.Errorf("config-mode: this database is not initialized (run \"birdy init\" first)")
	}
	return settings, nil
}

func pendingConfigApply(st *store.Store) (store.ConfigVersion, bool, error) {
	pending, waiting, err := st.PendingConfigVersion()
	if err != nil {
		return store.ConfigVersion{}, false, fmt.Errorf("config-mode: check for a pending apply: %w", err)
	}
	return pending, waiting, nil
}

func refuseWhilePending(st *store.Store) error {
	pending, waiting, err := pendingConfigApply(st)
	if err != nil {
		return err
	}
	if !waiting {
		return nil
	}
	return fmt.Errorf("config-mode: apply %d is still pending (until %s); confirm or roll it back first",
		pending.ID, pending.Deadline.UTC().Format(time.RFC3339))
}

func printConfigMode(st *store.Store) error {
	settings, err := storedSettings(st)
	if err != nil {
		return err
	}
	out := &configReport{out: os.Stdout}
	out.printf("config mode: %s\n", settings.ConfigMode)
	if settings.ConfigMode == store.ConfigModeAdaptive {
		writeConfigBaseline(out, settings.ConfigBaseline)
	} else {
		out.println("birdy renders the whole config from its model; hand edits are lost on the next apply.")
	}
	pending, waiting, err := pendingConfigApply(st)
	if err != nil {
		return out.result("config-mode", err)
	}
	if waiting {
		out.printf("apply %d is pending, so a mode switch is refused until it is confirmed or rolled back.\n", pending.ID)
	}
	return out.result("config-mode", nil)
}

// switchToAdaptiveMode adopts the files on disk as the baseline later applies
// diff against; it writes no config file and triggers no reload.
func switchToAdaptiveMode(st *store.Store, opts modeSwitchOptions) error {
	settings, err := storedSettings(st)
	if err != nil {
		return err
	}
	disk, err := readDiskConfig(opts.root, opts.birdConf)
	if err != nil {
		return fmt.Errorf("config-mode adaptive: %w", err)
	}
	if err := refuseWhilePending(st); err != nil {
		return err
	}
	out := &configReport{out: opts.out}
	out.println("Adopting these files as the adaptive baseline:")
	writeConfigBaseline(out, disk.baseline)
	if settings.ConfigMode == store.ConfigModeAdaptive {
		out.printf("Already adaptive; the baseline is refreshed, %d file(s) differed from the previous one.\n",
			countChangedBaselineFiles(settings.ConfigBaseline, disk.baseline))
	}
	if err := out.result("config-mode adaptive", nil); err != nil {
		return err
	}
	if err := st.AdoptConfigBaseline(disk.baseline); err != nil {
		return configModeWriteError(store.ConfigModeAdaptive, err)
	}
	out.println("\nConfig mode is now adaptive. No config file was written and BIRD was not reloaded.")
	return out.result("config-mode adaptive: baseline adopted", nil)
}

// switchToNativeMode shows the full replacement and switches only on explicit
// confirmation; the switch itself writes no config file and triggers no reload.
func switchToNativeMode(st *store.Store, opts modeSwitchOptions) error {
	settings, err := storedSettings(st)
	if err != nil {
		return err
	}
	out := &configReport{out: opts.out}
	if settings.ConfigMode == store.ConfigModeNative {
		out.println("Config mode is already native, nothing to do.")
		return out.result("config-mode native", nil)
	}
	if err := refuseWhilePending(st); err != nil {
		return err
	}
	// The adopted baseline names the live files; the flags only cover an adaptive
	// install without one.
	if !settings.ConfigBaseline.Empty() {
		opts.root, opts.birdConf = settings.ConfigBaseline.Root, settings.ConfigBaseline.Entry
	}
	disk, err := readDiskConfig(opts.root, opts.birdConf)
	if err != nil {
		return fmt.Errorf("config-mode native: %w", err)
	}
	rendered, err := renderNativeConfig(st)
	if err != nil {
		return err
	}
	writeNativeModePreview(out, settings.ConfigBaseline.LogicalHash, disk, rendered)
	if err := out.result("config-mode native", nil); err != nil {
		return err
	}
	if !opts.skipPrompt {
		if err := confirmConfigModeSwitch(opts.out, opts.in, store.ConfigModeNative); err != nil {
			return err
		}
	}
	if err := st.SwitchToNativeConfigMode(); err != nil {
		return configModeWriteError(store.ConfigModeNative, err)
	}
	out.println("Config mode is now native.")
	return out.result("config-mode native: mode switched", nil)
}

func writeNativeModePreview(out *configReport, baselineHash string, disk diskConfig, rendered string) {
	if baselineHash != disk.baseline.LogicalHash {
		out.println("Note: the files on disk no longer match the adopted baseline; the diff shows them as they are.")
	}
	out.printf("Full replacement: native writes the rendered config over these %d file(s). Secrets are masked.\n\n",
		len(disk.baseline.Files))
	added, removed := writeReplacementDiff(out, render.MaskPasswords(disk.logical), rendered)
	switch {
	case added == 0 && removed == 0:
		out.println("\nThe files on disk already match the rendered config.")
	default:
		out.printf("\n%d lines added, %d removed.\n", added, removed)
	}
	out.println("\nThe switch writes no config file and does not reload BIRD. The next apply replaces the file set in full.")
}

// renderNativeConfig renders what a native apply would write, masked because
// the operator may paste it elsewhere.
func renderNativeConfig(st *store.Store) (string, error) {
	in, reason, err := renderinput.BuildInput(st, true)
	if err != nil {
		return "", fmt.Errorf("config-mode native: %w", err)
	}
	if reason != "" {
		return "", fmt.Errorf("config-mode native: %s", reason)
	}
	cfg, err := render.Config(in)
	if err != nil {
		return "", fmt.Errorf("config-mode native: render config: %w", err)
	}
	return cfg, nil
}

// confirmConfigModeSwitch asks the mode name back, so a stray Enter cannot
// approve a full replacement; a closed stdin counts as no answer.
func confirmConfigModeSwitch(out io.Writer, in io.Reader, want string) error {
	if _, err := fmt.Fprintf(out, "\nType %q to switch, anything else aborts: ", want); err != nil {
		return fmt.Errorf("config-mode: write confirmation prompt: %w", err)
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("config-mode: read confirmation: %w", err)
	}
	if strings.TrimSpace(line) != want {
		return fmt.Errorf("config-mode: %q was not confirmed, the mode is unchanged (pass --yes for a scripted switch)", want)
	}
	return nil
}

// configModeWriteError spells out the one refusal worth explaining: an apply
// that became pending after the pre-check. The store refused the whole
// transaction, so nothing was written.
func configModeWriteError(mode string, err error) error {
	if errors.Is(err, store.ErrConfigApplyPending) {
		return fmt.Errorf("config-mode %s: an apply became pending meanwhile, the mode is unchanged", mode)
	}
	return fmt.Errorf("config-mode %s: %w", mode, err)
}
