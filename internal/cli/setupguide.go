package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/kit/internal/guide"
)

func newSetupCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:         "setup",
		Short:       "Instructions for an agent setting up a Mac in use with kit init",
		Annotations: map[string]string{brief: "instructions for an agent setting up a Mac in use"},
		Long: `Print the guide for an agent, Claude or another, about to set up a Mac in
use with kit init: what to check first, the questions to put to the
person, running kit init, and what to tell the person after. It's plain
text, at a terminal or not, and takes no --json. Once kit looks after the
Mac, kit agent is the guide.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.textOnly(cmd); err != nil {
				return err
			}
			_, err := io.WriteString(a.Stdout, guide.Setup())
			return err
		},
	}
}
