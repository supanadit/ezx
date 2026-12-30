package terminal

import (
	"fmt"

	"github.com/spf13/cobra"
)

// TypesHandler wires the `ezx types` subcommand to emit the TypeScript
// declaration file (ezx.d.ts) for the ezx host API.
type TypesHandler struct {
	dts string
}

// NewTypesHandler registers the `types` subcommand on rootCmd.
func NewTypesHandler(rootCmd *cobra.Command, dts string) {
	h := &TypesHandler{dts: dts}
	rootCmd.AddCommand(h.typesCmd())
}

func (h *TypesHandler) typesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "types",
		Short: "Print TypeScript definitions (ezx.d.ts) for the ezx host API",
		Long: `Print the TypeScript ambient module declarations (ezx.d.ts) matching
this ezx binary's host API. Redirect output to ezx.d.ts in your project so
editors and tsc can type-check bootstrap scripts.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprint(cmd.OutOrStdout(), h.dts)
			return err
		},
	}
}
