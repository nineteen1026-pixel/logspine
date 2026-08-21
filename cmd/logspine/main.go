// Command logspine runs the segmented log storage engine.
//
// With -once the process performs startup recovery, one maintenance pass and
// a self test append, prints a summary, and exits. That mode exists so that
// a container build or a deployment script can prove the binary works
// against a real data directory without leaving a server running.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nineteen1026-pixel/logspine/internal/clock"
	"github.com/nineteen1026-pixel/logspine/internal/config"
	"github.com/nineteen1026-pixel/logspine/internal/server"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "logspine:", err)
		os.Exit(1)
	}
}

// run parses flags and dispatches, taking the output writer as an argument
// so that the behaviour is exercisable from a test.
func run(args []string, out *os.File) error {
	fs := flag.NewFlagSet("logspine", flag.ContinueOnError)
	fs.SetOutput(out)

	defaults := config.Default()
	dir := fs.String("dir", defaults.Dir, "data directory")
	addr := fs.String("addr", defaults.Addr, "address the read only ops API listens on")
	streams := fs.String("streams", strings.Join(defaults.Streams, ","), "comma separated stream names")
	segMax := fs.Int64("segment-max-bytes", defaults.SegmentMaxBytes, "roll a segment once it would exceed this size")
	interval := fs.Duration("maintenance-interval", time.Minute, "how often to enforce retention and persist checkpoints")
	once := fs.Bool("once", false, "recover, run one maintenance pass, print a summary and exit")
	showVersion := fs.Bool("version", false, "print the build version and exit")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Fprintln(out, "logspine", server.Version)
		return nil
	}

	cfg := defaults
	cfg.Dir = *dir
	cfg.Addr = *addr
	cfg.SegmentMaxBytes = *segMax
	cfg.Streams = splitStreams(*streams)
	if err := cfg.Validate(); err != nil {
		return err
	}

	srv, err := server.New(server.Options{Config: cfg, Clock: clock.NewSystem()})
	if err != nil {
		return err
	}
	defer srv.Close()

	if *once {
		return runOnce(srv, out)
	}
	return serve(srv, *interval, out)
}

// splitStreams turns the comma separated flag value into a name list,
// dropping empty entries so that a trailing comma is not an error.
func splitStreams(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if name := strings.TrimSpace(p); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// runOnce proves the engine round trips on this machine: it appends one
// self test record per stream, reads it back, runs maintenance and reports.
func runOnce(srv *server.Server, out *os.File) error {
	cfg := srv.Config()
	for _, name := range cfg.Streams {
		stream, ok := srv.Topics().Stream(name)
		if !ok {
			return fmt.Errorf("stream %q was not opened", name)
		}
		offset, err := stream.Append([]byte("logspine.selftest"), []byte(server.Version))
		if err != nil {
			return err
		}
		if err := stream.ObserveAck("local", offset+1); err != nil {
			return err
		}
		got, err := stream.Read(offset, 1)
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].KeyString() != "logspine.selftest" {
			return fmt.Errorf("stream %q did not read back the self test record", name)
		}
	}

	report, err := srv.RunOnce()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "dir=%s streams=%d records=%d bytes=%d reclaimed=%d status=%s\n",
		cfg.Dir, report.Streams, report.Records, report.Bytes, report.SegmentsDeleted, report.Status)
	for _, st := range srv.Topics().Stats() {
		fmt.Fprintf(out, "  stream=%s start=%d next=%d hw=%d segments=%d bytes=%d\n",
			st.Name, st.StartOffset, st.NextOffset, st.HighWatermark, st.Segments, st.Bytes)
	}
	fmt.Fprintln(out, "ONCE_OK")
	return srv.Close()
}

// serve runs the ops API until the process is asked to stop, with the
// maintenance loop running alongside it.
func serve(srv *server.Server, interval time.Duration, out *os.File) error {
	stop := make(chan struct{})
	go srv.Maintain(interval, stop)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	fmt.Fprintf(out, "logspine %s listening on %s dir=%s streams=%s\n",
		server.Version, srv.Addr(), srv.Config().Dir, strings.Join(srv.Config().Streams, ","))

	select {
	case err := <-errCh:
		close(stop)
		return err
	case sig := <-signals:
		close(stop)
		fmt.Fprintln(out, "shutting down on", sig)
		return srv.Close()
	}
}
