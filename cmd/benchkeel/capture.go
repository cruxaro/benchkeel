package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/orivstelq/benchkeel"
)

type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(data []byte) (int, error) {
	if len(data) > b.max-b.Len() {
		return 0, errors.New("benchmark subprocess output exceeded capture limit")
	}
	return b.Buffer.Write(data)
}

func measure(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("measure", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repeat := flags.Int("samples", 7, "independent measurement invocations")
	warmup := flags.Int("warmup", 1, "unrecorded initial invocations")
	timeout := flags.Duration("timeout", 4*time.Second, "timeout for each invocation")
	label := flags.String("label", "", "label for this run")
	workload := flags.String("workload", "", "tag for the workload and input")
	goVersion := flags.String("go-version", "", "compiler version used to build the benchmark")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() == 0 || *repeat < 5 || *repeat > 24 || *warmup < 0 || *warmup > 3 ||
		*timeout < 10*time.Millisecond || *timeout > 15*time.Second {
		return errors.New("provide a command, 5..24 samples, 0..3 warmups, and 10ms..15s timeout")
	}
	if len(*label) > 128 || len(*workload) > 256 || len(*goVersion) > 48 ||
		strings.IndexFunc(*label+*workload+*goVersion, func(c rune) bool { return c < 32 || c == 127 }) != -1 {
		return errors.New("invalid or oversized capture metadata")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	var result benchkeel.Run
	for i := 0; i < *repeat+*warmup; i++ {
		run, err := observe(ctx, flags.Args(), *timeout)
		if err != nil {
			return fmt.Errorf("invocation %d: %w", i+1, err)
		}
		if i < *warmup {
			continue
		}
		if result.Version == 0 {
			result = run
			continue
		}
		if !reflect.DeepEqual(run.Env, result.Env) || len(run.Latency) != len(result.Latency) {
			return errors.New("benchmark names or environment changed between repetitions")
		}
		for name, values := range result.Latency {
			matched := run.Latency[name]
			if len(matched) != 1 {
				return errors.New("expected the same single observation per benchmark in each invocation")
			}
			result.Latency[name] = append(values, matched[0])
		}
	}
	result.Label = *label
	for _, field := range []struct{ key, value string }{{"workload", *workload}, {"goversion", *goVersion}} {
		if field.value == "" {
			continue
		}
		if existing := result.Env[field.key]; existing != "" && existing != field.value {
			return fmt.Errorf("command output %s conflicts with supplied metadata", field.key)
		}
		result.Env[field.key] = field.value
	}
	if err := result.Validate(); err != nil {
		return err
	}
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(result)
}

func observe(ctx context.Context, args []string, timeout time.Duration) (benchkeel.Run, error) {
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 250 * time.Millisecond
	stdout, stderr := &cappedBuffer{max: benchkeel.MaxRunBytes}, &cappedBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return benchkeel.Run{}, ctx.Err()
	}
	if err != nil {
		return benchkeel.Run{}, err
	}
	run, err := benchkeel.DecodeRun(bytes.NewReader(stdout.Bytes()))
	if err != nil {
		return run, err
	}
	for _, samples := range run.Latency {
		if len(samples) != 1 {
			return benchkeel.Run{}, errors.New("each invocation must emit one observation per benchmark")
		}
	}
	return run, nil
}
