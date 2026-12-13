package secrets

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
)

// Runner runs a helper program (security, secret-tool). Tests replace it with a fake.
type Runner interface {
	// Run feeds stdin and returns stdout and the exit code; err only when it could not run at all.
	Run(ctx context.Context, stdin []byte, name string, args ...string) (stdout []byte, exit int, err error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	// stderr is dropped: helpers may echo input there.
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), ee.ExitCode(), nil
	}
	if err != nil {
		return nil, -1, err
	}
	return out.Bytes(), 0, nil
}

func timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}
