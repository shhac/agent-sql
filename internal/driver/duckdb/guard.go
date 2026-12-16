package duckdb

import (
	"strings"
	"unicode"

	"github.com/shhac/agent-sql/internal/errors"
)

// rejectShellCommand refuses input the duckdb CLI would read as one of its own
// dot-commands instead of SQL. The driver hands SQL to the CLI, and the CLI
// runs `.shell` and `.system` as OS commands, `.output` and `.once` as file
// writes, `.read` as a script. None of that is a query, with or without
// --write.
//
// DuckDB 2.0 honours a dot-command only at the very start of the input. The
// check is per line because other CLI versions read their input line by line.
// A line that merely starts with a number such as `.5` is still SQL.
func rejectShellCommand(sql string) error {
	for _, line := range strings.FieldsFunc(sql, isLineBreak) {
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		if len(trimmed) < 2 || trimmed[0] != '.' || !isCommandStart(rune(trimmed[1])) {
			continue
		}
		return errors.New(
			"DuckDB shell commands are not allowed: a line starts with \".\" followed by a name.",
			errors.FixableByAgent,
		).WithHint("Send SQL only. If this is a qualified name split across lines, keep the dot at the end of the previous line.")
	}
	return nil
}

func isLineBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == '\u0085' || r == '\u2028' || r == '\u2029'
}

func isCommandStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}
