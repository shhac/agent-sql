package shared

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	"github.com/shhac/agent-sql/internal/errors"
)

func TestMakeContext(t *testing.T) {
	ctx, cancel := MakeContext(0)
	defer cancel()
	if _, has := ctx.Deadline(); has {
		t.Error("a zero timeout set a deadline")
	}
	ctx, cancel = MakeContext(50)
	defer cancel()
	if _, has := ctx.Deadline(); !has {
		t.Error("a timeout set no deadline")
	}
}

// A driver reports a passed deadline in its library's words. The caller needs
// to be told it was the timeout, and that waiting longer is the remedy.
func TestTimedOut(t *testing.T) {
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()
	live := context.Background()
	driverErr := stderrors.New("pq: canceling statement due to user request")

	if err := timedOut(live, driverErr, 500); err != driverErr {
		t.Errorf("a failure before the deadline was rewritten: %v", err)
	}
	if err := timedOut(expired, nil, 500); err != nil {
		t.Errorf("success was turned into a timeout: %v", err)
	}
	err := timedOut(expired, driverErr, 500)
	var qerr *errors.QueryError
	if !errors.As(err, &qerr) || qerr.FixableBy != errors.FixableByRetry {
		t.Fatalf("err = %v, want a retryable timeout", err)
	}
	if qerr.Error() != "Timed out after 500ms." || qerr.Hint != errors.HintTimeout {
		t.Errorf("err = %q, hint = %q", qerr.Error(), qerr.Hint)
	}
}
