package commands

import (
	"testing"

	"github.com/spf13/pflag"
)

// TestFindDoesNotPanicOnFlagMerge guards against the pflag panic that fires
// when a command's local flag redefines a root persistent shorthand: cobra
// merges persistent flags into the matched command during Find, panicking on
// duplicate shorthands. This took down every flagged `xmdb create`/`clone`
// run when root briefly gained a -v alias for --verbose. Find() on the
// flagged commands reproduces that exact code path.
func TestFindDoesNotPanicOnFlagMerge(t *testing.T) {
	for _, args := range [][]string{
		{"create", "somedb"},
		{"clone", "src", "dst"},
		{"list"},
	} {
		if _, _, err := rootCmd.Find(args); err != nil {
			t.Errorf("Find(%v): %v", args, err)
		}
	}
}

// TestNoRootShorthandConflicts audits the flag sets directly so the failure
// message names the colliding flags instead of a stack trace.
func TestNoRootShorthandConflicts(t *testing.T) {
	rootShorthands := map[string]string{}
	record := func(f *pflag.Flag) {
		if f.Shorthand != "" {
			rootShorthands[f.Shorthand] = f.Name
		}
	}
	rootCmd.PersistentFlags().VisitAll(record)
	rootCmd.NonInheritedFlags().VisitAll(record)

	for _, cmd := range rootCmd.Commands() {
		if cmd.Name() == "help" || cmd.Name() == "completion" {
			continue
		}
		cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if f.Shorthand == "" {
				return
			}
			if owner, dup := rootShorthands[f.Shorthand]; dup && owner != f.Name {
				t.Errorf("%s: local -%s (--%s) collides with root --%s",
					cmd.Name(), f.Shorthand, f.Name, owner)
			}
		})
	}
}
