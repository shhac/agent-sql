// Package shared provides helpers shared across CLI sub-packages.
package shared

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	libcli "github.com/shhac/lib-agent-cli/cli"

	"github.com/shhac/agent-sql/internal/driver"
	"github.com/shhac/agent-sql/internal/errors"
	"github.com/shhac/agent-sql/internal/resolve"
)

// GlobalFlags carries the persistent flags every command reads. The
// family-shared --format/--timeout/--debug live in the embedded
// libcli.Globals; the rest are agent-sql's own. The root command binds one
// instance and every command group reads that same instance.
type GlobalFlags struct {
	libcli.Globals // Format, TimeoutMS, Debug

	Connection string
	Expand     string
	Full       bool
	Compact    bool
}

// MakeContext returns a context with an optional timeout.
// The caller must defer cancel() to avoid resource leaks.
func MakeContext(timeoutMs int) (context.Context, context.CancelFunc) {
	ctx := context.Background()
	if timeoutMs > 0 {
		return context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	}
	return ctx, func() {}
}

// WithConnection resolves a read-only connection, runs fn, and handles
// cleanup. Errors from resolution or fn are propagated to the caller (cobra);
// libcli.Run renders them as the family's structured JSON on stderr exactly
// once. This helper does NOT pre-render — doing so under libcli.Run would
// double-print.
func WithConnection(conn string, timeout int, fn func(ctx context.Context, drv driver.Connection) error) error {
	return Connect(resolve.Opts{Connection: conn}, timeout, fn)
}

// Connect is WithConnection for a caller that needs to say more than which
// connection, such as asking for write mode.
func Connect(opts resolve.Opts, timeout int, fn func(ctx context.Context, drv driver.Connection) error) error {
	ctx, cancel := MakeContext(timeout)
	defer cancel()

	drv, err := resolve.Resolve(ctx, opts)
	if err != nil {
		return timedOut(ctx, err, timeout)
	}
	defer func() { _ = drv.Close() }()

	return timedOut(ctx, fn(ctx, drv), timeout)
}

// timedOut names a failure that happened because the command's own deadline
// passed. Drivers report it as whatever their library says ("context deadline
// exceeded", a cancelled statement), none of which tells the caller that
// waiting longer is the remedy.
func timedOut(ctx context.Context, err error, timeoutMs int) error {
	if err == nil || !stderrors.Is(ctx.Err(), context.DeadlineExceeded) {
		return err
	}
	return errors.New(fmt.Sprintf("Timed out after %dms.", timeoutMs), errors.FixableByRetry).
		WithHint(errors.HintTimeout)
}
