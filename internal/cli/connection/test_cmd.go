package connection

import (
	"cmp"
	"context"

	"github.com/spf13/cobra"

	"github.com/shhac/agent-sql/internal/cli/shared"
	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/output"
)

// registerTest is the only command in this package that actually
// connects to a driver -- it lives in test_cmd.go (not test.go to
// avoid any possibility of the file being mistaken for a test file).
// The other commands (add/update/list/remove/set-default) operate on
// stored config only.
func registerTest(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	test := &cobra.Command{
		Use:   "test [alias]",
		Short: "Test connectivity for a connection",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			g := globals()
			alias := g.Connection
			if len(args) > 0 {
				alias = args[0]
			}
			return shared.WithConnection(alias, g.TimeoutMS, func(ctx context.Context, drv driver.Connection) error {
				result, err := drv.Query(ctx, "SELECT 1", driver.QueryOpts{})
				if err != nil {
					return err
				}
				output.PrintResult(g.Format, map[string]any{
					"ok":         true,
					"connection": cmp.Or(alias, "default"),
					"rows":       result.Rows,
				}, true)
				return nil
			})
		},
	}
	parent.AddCommand(test)
}
