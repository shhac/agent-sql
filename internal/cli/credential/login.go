package credential

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/shhac/agent-sql/internal/cli/shared"
	"github.com/shhac/agent-sql/internal/credential"
	"github.com/shhac/agent-sql/internal/driver/snowflake"
	"github.com/shhac/agent-sql/internal/errors"
	"github.com/shhac/agent-sql/internal/output"
)

type loginFlags struct {
	account, role string
	write         bool
	// secretGiven: --username, --password or --form came with the command,
	// which a credential that holds no secret has no use for.
	secretGiven bool
}

func addSnowflakeLogin(format, name string, flags loginFlags) error {
	if flags.secretGiven {
		return errors.New(
			"A snowflake-oauth credential holds no username or password; a person logs in with their browser.",
			errors.FixableByAgent,
		).WithHint("Drop --username, --password and --form.")
	}
	if flags.account == "" {
		return errors.New("A snowflake-oauth credential needs --account.", errors.FixableByAgent).
			WithHint("The account identifier of the connection it will log in to, e.g. --account myorg-myaccount.")
	}
	if _, err := snowflake.Origin(flags.account); err != nil {
		return err
	}

	storage, err := credential.Store(name, credential.Credential{
		Kind: credential.KindSnowflakeOAuth, Account: flags.account, Role: flags.role, WritePermission: flags.write,
	})
	if err != nil {
		return err
	}
	receipt := map[string]any{
		"ok":              true,
		"credential":      name,
		"kind":            credential.KindSnowflakeOAuth,
		"account":         flags.account,
		"writePermission": flags.write,
		"storage":         storage,
		"hint": fmt.Sprintf(
			"A person logs in once with: agent-sql credential login %s. Then: agent-sql connection add <alias> --driver snowflake --account %s --credential %s",
			name, flags.account, name),
	}
	if flags.role != "" {
		receipt["role"] = flags.role
	}
	output.PrintResult(format, receipt)
	return nil
}

func registerLogin(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	login := &cobra.Command{
		Use:   "login <name>",
		Short: "Log a person in for a snowflake-oauth credential (opens a browser)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			// Not the query timeout: a person is typing a password and
			// finding their phone. The login carries its own limit.
			expires, err := credential.Login(context.WithoutCancel(cmd.Context()), name, func(authorizeURL string) {
				fmt.Fprintf(os.Stderr, "Opening your browser to log in to Snowflake. If it does not open, visit:\n\n  %s\n\n", authorizeURL)
			})
			if err != nil {
				return err
			}
			receipt := map[string]any{"ok": true, "credential": name, "session": "logged in"}
			if !expires.IsZero() {
				receipt["access_token_expires"] = expires.UTC().Format(time.RFC3339)
			}
			output.PrintResult(globals().Format, receipt)
			return nil
		},
	}
	parent.AddCommand(login)
}

func registerLogout(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	logout := &cobra.Command{
		Use:   "logout <name>",
		Short: "Forget the login kept for a snowflake-oauth credential",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := credential.Logout(cmd.Context(), args[0]); err != nil {
				return err
			}
			output.PrintResult(globals().Format, map[string]any{"ok": true, "credential": args[0], "session": "logged out"})
			return nil
		},
	}
	parent.AddCommand(logout)
}

// loginListItem is the `credential list` row for a credential that logs in:
// what it is for and whether anyone is logged in, with no secret to mask.
func loginListItem(item map[string]any, name, kind string) map[string]any {
	item["kind"] = kind
	cred, err := credential.Get(name)
	if err == nil && cred != nil {
		item["account"] = cred.Account
		if cred.Role != "" {
			item["role"] = cred.Role
		}
	}
	state := credential.DescribeSession(name)
	item["session"] = state.Status
	if !state.AccessTokenExpires.IsZero() {
		item["access_token_expires"] = state.AccessTokenExpires.UTC().Format(time.RFC3339)
	}
	return item
}
