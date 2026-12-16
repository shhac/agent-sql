package credential

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	libcli "github.com/shhac/lib-agent-cli/cli"

	"github.com/shhac/agent-sql/internal/cli/shared"
	"github.com/shhac/agent-sql/internal/credential"
	"github.com/shhac/agent-sql/internal/errors"
	"github.com/shhac/agent-sql/internal/output"
)

const usageText = `credential — Manage stored credentials for SQL database authentication

COMMANDS:
  credential add <name> [--username <user>] [--password <pass>] [--write] [--form]
    Store a named credential (kind "password", the default). Overwrites if name already exists.
    SQLite credentials may omit username/password (only writePermission matters).
    Snowflake uses a PAT (Personal Access Token) as the password.
    --write grants permission for INSERT/UPDATE/DELETE/DDL operations.
    --form pops a native OS dialog so the user can type secrets directly
           into the operating system. The LLM driving the CLI never sees
           the typed values — only a redacted JSON receipt is returned on
           stdout. Requires a graphical desktop session; fails cleanly
           with fixable_by="human" if no GUI is available (SSH, headless).

  credential add <name> --kind snowflake-oauth --account <account> [--role <role>] [--write]
    A credential that holds no secret: a person logs in to Snowflake with
    their browser (company single sign-on included) and agent-sql keeps the
    session. --account is the one account it may be used with. --role limits
    the login to that role; without it the user's default role applies.

  credential login <name>
    HUMAN ONLY. Opens a browser to log in for a snowflake-oauth credential
    and waits up to 5 minutes. The session is kept in the OS keychain and
    refreshed automatically; queries never prompt. Requires an OS keychain.

  credential logout <name>
    Forget the session kept for a snowflake-oauth credential.

  credential remove <name>
    Remove a stored credential (and its login session, if any).

  credential list
    List all stored credentials (passwords always masked).
    Shows writePermission for each credential. A snowflake-oauth credential
    shows kind, account, role and session ("logged in", "logged out" or
    "unavailable") instead of a username and password.

WORKFLOW:
  1. Store credential:   agent-sql credential add acme --username deploy --password secret --write
  2. Add connections:    agent-sql connection add prod --driver pg --credential acme
                         agent-sql connection add staging --driver pg --credential acme
  3. Rotate password:    agent-sql credential add acme --username deploy --password new-secret --write
     All connections referencing "acme" pick up the new password automatically.

LLM SAFETY:
  When configuring credentials on behalf of a non-technical user, never put
  pasted secrets into --password. Instead, run:
    agent-sql credential add <name> [--username <u>] [--write] --form
  The user will see a native popup on their screen and type the secret
  directly into the OS. The CLI returns only a redacted JSON receipt.

SQLITE NOTE:
  SQLite credentials typically only need --write to enable write mode.
  Username/password are optional since SQLite uses file-system permissions.
    agent-sql credential add local-write --write
    agent-sql connection add mydb --driver sqlite --path ./data.db --credential local-write

SNOWFLAKE NOTE:
  Two ways to authenticate. Prefer the login when a person is at the machine:
  nothing long-lived is stored.

  Browser login (no stored secret):
    agent-sql credential add sf-me --kind snowflake-oauth --account myorg-myaccount
    agent-sql credential login sf-me        # a person runs this, once
    agent-sql connection add sf-prod --driver snowflake --account myorg-myaccount --database MYDB --credential sf-me
  When the session has ended, queries fail with fixable_by "human" and the
  hint "agent-sql credential login <name>". An agent cannot do that step.
  It uses Snowflake's built-in OAuth client for local applications; an
  account that does not have it yet shows an error page instead of a login.

  PAT (Personal Access Token) stored as the password; no --username needed:
    agent-sql credential add sf-cred --form
    agent-sql connection add sf-prod --driver snowflake --account myorg-myaccount --database MYDB --credential sf-cred

KEYCHAIN:
  Secrets go to the OS keychain when there is one (macOS Keychain, Linux
  Secret Service, Windows Credential Manager); the add receipt says
  "storage":"keychain". With no keychain they are written to
  credentials.json in plaintext, with a notice on stderr.
  A locked keychain is never worked around: add, remove and any command that
  needs the credential fail with fixable_by "human" until it is unlocked.
  credential list shows "unavailable" for an entry whose secret cannot be
  read right now.

CONFIG: ~/.config/agent-sql/credentials.json (respects XDG_CONFIG_HOME)
`

// Register adds the credential command group to root.
func Register(root *cobra.Command, globals func() *shared.GlobalFlags) {
	cred := &cobra.Command{
		Use:   "credential",
		Short: "Manage stored credentials",
	}
	libcli.HandleUnknownCommand(cred, "run 'agent-sql credential usage' to see the available commands")

	registerAdd(cred, globals)
	registerLogin(cred, globals)
	registerLogout(cred, globals)
	registerRemove(cred, globals)
	registerList(cred, globals)

	shared.RegisterUsage(cred, "credential", usageText)

	root.AddCommand(cred)
}

func registerAdd(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	var (
		kind     string
		username string
		password string
		account  string
		role     string
		write    bool
		form     bool
	)

	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or update a stored credential",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed, err := credential.ParseKind(kind)
			if err != nil {
				return err
			}
			if parsed == credential.KindSnowflakeOAuth {
				return addSnowflakeLogin(globals().Format, args[0], loginFlags{
					account: account, role: role, write: write,
					secretGiven: username != "" || password != "" || form,
				})
			}
			if account != "" || role != "" {
				return errors.New("--account and --role belong to --kind "+credential.KindSnowflakeOAuth+".", errors.FixableByAgent)
			}
			return addPassword(cmd.Context(), globals().Format, args[0], passwordFlags{
				username: username, password: password, write: write, form: form,
			})
		},
	}
	add.Flags().StringVar(&kind, "kind", "", "Credential kind: password (default) or snowflake-oauth (browser login, no stored secret)")
	add.Flags().StringVar(&username, "username", "", "Database username")
	add.Flags().StringVar(&password, "password", "", "Database password")
	add.Flags().StringVar(&account, "account", "", "Snowflake account the login is for (snowflake-oauth)")
	add.Flags().StringVar(&role, "role", "", "Snowflake role to limit the login to (snowflake-oauth; default: the user's default role)")
	add.Flags().BoolVar(&write, "write", false, "Allow write operations")
	add.Flags().BoolVar(&form, "form", false, "Prompt for missing secrets via a native OS dialog (LLM never sees the input)")
	parent.AddCommand(add)
}

type passwordFlags struct {
	username, password string
	write, form        bool
}

func addPassword(ctx context.Context, format, name string, flags passwordFlags) error {
	username, password := flags.username, flags.password
	if flags.form {
		filledUser, filledPass, err := promptMissingViaDialog(ctx, name, username, password)
		if err != nil {
			return err
		}
		username, password = filledUser, filledPass
	}

	storage, err := credential.Store(name, credential.Credential{
		Username:        username,
		Password:        password,
		WritePermission: flags.write,
	})
	if err != nil {
		return err
	}
	if storage == credential.StorageFile {
		output.Notice("credentials stored in plaintext (no OS keychain available)", "")
	}

	output.PrintResult(format, map[string]any{
		"ok":              true,
		"credential":      name,
		"username":        username,
		"writePermission": flags.write,
		"storage":         storage,
		"hint":            fmt.Sprintf("Use with: agent-sql connection add <alias> --driver <pg|cockroachdb|sqlite|duckdb|mysql|mariadb|snowflake|mssql> --credential %s", name),
	})
	return nil
}

func registerRemove(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	remove := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a stored credential",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := credential.Remove(args[0]); err != nil {
				return err
			}
			output.PrintResult(globals().Format, map[string]any{"ok": true, "removed": args[0]})
			return nil
		},
	}
	parent.AddCommand(remove)
}

func registerList(parent *cobra.Command, globals func() *shared.GlobalFlags) {
	list := &cobra.Command{
		Use:   "list",
		Short: "List stored credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			names := credential.List()

			items := make([]any, 0, len(names))
			for _, name := range names {
				if item, ok := listItem(name); ok {
					items = append(items, item)
				}
			}

			output.PrintList(globals().Format, items, nil)
			return nil
		},
	}
	parent.AddCommand(list)
}

// listItem is one row of `credential list`. A credential whose secret cannot
// be read right now is still listed, with the reason, rather than dropped or
// shown with placeholder values.
func listItem(name string) (map[string]any, bool) {
	summary, ok := credential.Describe(name)
	if !ok {
		return nil, false
	}
	item := map[string]any{"name": name, "writePermission": summary.WritePermission}
	if summary.LogsIn() {
		return loginListItem(item, name, summary.Kind), true
	}
	cred, err := credential.Get(name)
	if err != nil {
		item["unavailable"] = err.Error()
		return item, true
	}
	if cred == nil {
		return nil, false
	}
	item["username"] = cred.Username
	item["password"] = mask(cred.Password)
	return item, true
}

func mask(secret string) string {
	if secret == "" {
		return ""
	}
	return "****"
}
