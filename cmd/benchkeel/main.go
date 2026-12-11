package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/orivstelq/benchkeel"
)

//go:embed report.html
var template []byte

const usage = "Usage: benchkeel measure [flags] COMMAND [ARG...] | benchkeel compare [flags] BASELINE CANDIDATE"

func main() {
	status, err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "benchkeel:", err)
	}
	os.Exit(status)
}

func code(err error) (int, error) {
	if err != nil {
		return 2, err
	}
	return 0, nil
}

func run(ctx context.Context, args []string, out, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, usage)
		return code(err)
	}
	switch args[0] {
	case "--version", "version":
		_, err := fmt.Fprintln(out, "benchkeel 0.1.0")
		return code(err)
	case "measure":
		return code(measure(ctx, args[1:], out, stderr))
	case "compare":
		return compare(args[1:], out, stderr)
	default:
		return 2, errors.New("expected measure or compare")
	}
}

func parseFile[T any](path string, decoder func(io.Reader) (T, error)) (T, error) {
	var zero T
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return zero, err
	}
	defer file.Close()
	meta, err := file.Stat()
	if err != nil {
		return zero, err
	}
	if !meta.Mode().IsRegular() {
		return zero, errors.New("comparison input must be a regular file")
	}
	return decoder(file)
}

func compare(args []string, out, stderr io.Writer) (int, error) {
	flags := flag.NewFlagSet("compare", flag.ContinueOnError)
	flags.SetOutput(stderr)
	name := flags.String("bench", "", "exact benchmark identity")
	format := flags.String("format", "json", "json or html")
	threshold := flags.Float64("threshold", 5, "practically relevant change in percent")
	beforeProfile := flags.String("baseline-profile", "", "gzip pprof CPU profile of baseline")
	afterProfile := flags.String("candidate-profile", "", "gzip pprof CPU profile of candidate")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		return 2, err
	}
	if flags.NArg() != 2 || (*format != "json" && *format != "html") || (*beforeProfile == "") != (*afterProfile == "") {
		return 2, errors.New("expected two benchmark files, a paired profile selection, and json or html")
	}
	before, err := parseFile(flags.Arg(0), benchkeel.DecodeRun)
	if err != nil {
		return 2, fmt.Errorf("baseline: %w", err)
	}
	after, err := parseFile(flags.Arg(1), benchkeel.DecodeRun)
	if err != nil {
		return 2, fmt.Errorf("candidate: %w", err)
	}
	if before.Label == "" {
		before.Label = "Baseline"
	}
	if after.Label == "" {
		after.Label = "Candidate"
	}
	report, err := benchkeel.Compare(before, after, *name, *threshold)
	if err != nil {
		return 2, err
	}
	if *beforeProfile != "" {
		left, err := parseFile(*beforeProfile, benchkeel.DecodeProfile)
		if err != nil {
			return 2, fmt.Errorf("baseline profile: %w", err)
		}
		right, err := parseFile(*afterProfile, benchkeel.DecodeProfile)
		if err != nil {
			return 2, fmt.Errorf("candidate profile: %w", err)
		}
		report.Flame, err = benchkeel.BuildFlame(left, right)
		if err != nil {
			return 2, err
		}
	}
	if *format == "html" {
		err = html(out, report)
	} else {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		err = enc.Encode(report)
	}
	if err != nil {
		return 2, err
	}
	switch report.Status {
	case "regression":
		return 1, nil
	case "insufficient_samples", "incomparable":
		return 3, nil
	}
	return 0, nil
}

func html(out io.Writer, report benchkeel.Comparison) error {
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	before, after, ok := bytes.Cut(template, []byte("<!-- COMPARISON_DATA -->"))
	if !ok {
		return errors.New("invalid compiled report template")
	}
	for _, part := range [][]byte{before, data, after} {
		if _, err := out.Write(part); err != nil {
			return err
		}
	}
	return nil
}
