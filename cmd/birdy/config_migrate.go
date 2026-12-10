package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/valcryst/birdy-ng/internal/birdcfg"
	"github.com/valcryst/birdy-ng/internal/birdmigrate"
	birdconf "github.com/valcryst/birdy-ng/internal/render"
)

const diffContextLines = 3

// cmdConfigMigrate is the only path that rewrites syntax; the other subcommands
// leave it as written. No file, database or socket is touched.
func cmdConfigMigrate(args []string) error {
	flags, err := parseConfigTargetFlags("config migrate", args)
	if err != nil {
		return fmt.Errorf("config migrate: %w", err)
	}
	return runConfigMigrate(context.Background(), flags, os.Stdout)
}

// runConfigMigrate counts the candidate as migrated only once `bird -p`
// accepted it, so a skipped check stays an error.
func runConfigMigrate(ctx context.Context, flags configTargetFlags, writer io.Writer) error {
	out := &configReport{out: writer}
	parsed := birdcfg.ParseConfigTree(flags.Target.Root, flags.Target.Entry)
	if len(parsed.Diagnostics) != 0 {
		writeDiagnostics(out, parsed.Diagnostics)
		return out.result("config migrate", fmt.Errorf("config migrate: the config has %d diagnostic%s, nothing was migrated",
			len(parsed.Diagnostics), pluralSuffix(len(parsed.Diagnostics))))
	}
	result, err := birdmigrate.Migrate(parsed, flags.Target.Root)
	if err != nil {
		return out.result("config migrate", fmt.Errorf("config migrate: %w", err))
	}
	candidate := result.FileSet.Parse()
	if len(candidate.Diagnostics) != 0 {
		writeDiagnostics(out, candidate.Diagnostics)
		return out.result("config migrate", fmt.Errorf("config migrate: the candidate has %d diagnostic%s and is not a valid config",
			len(candidate.Diagnostics), pluralSuffix(len(candidate.Diagnostics))))
	}

	writeMigrationReport(out, result)
	verdict := checkConfigCandidate(ctx, flags.Binary, candidate.Logical)
	writeCheckVerdict(out, verdict)
	switch {
	case verdict.Skipped != "":
		return out.result("config migrate", fmt.Errorf("config migrate: the candidate is unverified, bird -p did not run: %s", verdict.Skipped))
	case verdict.Failed():
		return out.result("config migrate", fmt.Errorf("config migrate: bird -p rejected the candidate with %d error%s",
			len(verdict.Errors), pluralSuffix(len(verdict.Errors))))
	}
	return out.result("config migrate", nil)
}

// writeMigrationReport attributes each diff to the file the parser read, not
// to the concatenated config. A file whose secrets cannot be located loses only
// its diff.
func writeMigrationReport(out *configReport, result *birdmigrate.Result) {
	out.printf("migrate: %d change%s, %d left unchanged\n",
		len(result.Report.Changes), pluralSuffix(len(result.Report.Changes)), len(result.Report.Diagnostics))
	for _, change := range result.Report.Changes {
		out.printf("change: %s: %s\n", change.Span.String(), change.Summary)
	}
	for _, diagnostic := range result.Report.Diagnostics {
		out.printf("left unchanged: %s: %s\n", diagnostic.Span.String(), diagnostic.Message)
	}
	for _, file := range result.FileSet.Files {
		if !file.Changed() {
			continue
		}
		if err := writeFileDiff(out, file); err != nil {
			out.printf("\ndiff: %s withheld: %v\n", file.SourcePath, err)
		}
	}
}

// writeFileDiff masks both sides first, so an unchanged secret is no diff and
// no live secret reaches stdout.
func writeFileDiff(out *configReport, file birdcfg.FileSetFile) error {
	source, err := birdcfg.MaskConfigSecrets(file.Source)
	if err != nil {
		return err
	}
	content, err := birdcfg.MaskConfigSecrets(file.Content)
	if err != nil {
		return err
	}
	hunks := birdconf.Diff(source, content, diffContextLines)
	if len(hunks) == 0 {
		return nil
	}
	out.printf("\n--- %s\n", file.SourcePath)
	out.printf("+++ %s (migrated)\n", file.SourcePath)
	out.writeDiffHunks(hunks)
	return nil
}
