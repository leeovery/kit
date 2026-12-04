package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/kit/internal/guide"
)

// errNotInit is kit setup given what kit init takes, as kit setup took
// before kit init was its name.
var errNotInit = errors.New("kit setup prints the agent's guide to setting this Mac up, and takes nothing; kit init sets this Mac up, with --create, --join, --mac and the rest of its flags (kit init --help)")

func newSetupCommand(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:         "setup",
		Short:       "Instructions for an agent setting up a Mac in use with kit init",
		Annotations: map[string]string{brief: "instructions for an agent setting up a Mac in use"},
		Long: `Print the guide for an agent, Claude or another, about to set up a Mac in
use with kit init: what to check first, the questions to put to the
person, running kit init, and what to tell the person after. It's plain
text, at a terminal or not, and takes no --json. Once kit looks after the
Mac, kit agent is the guide.`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("kit setup was given %s: %w", args[0], errNotInit)}
			}
			return nil
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			if a.json {
				return usageError{fmt.Errorf("kit setup prints text; it takes no --json: %w", errNotInit)}
			}
			_, err := io.WriteString(a.Stdout, guide.Setup())
			return err
		},
	}
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{fmt.Errorf("%w: %w", err, errNotInit)}
	})
	return cmd
}
