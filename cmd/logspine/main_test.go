package main

import (
	"os"
	"strings"
	"testing"
)

// tempOutput returns a fresh file rooted in the test's own temp directory
// that run can write its output to, standing in for the *os.File run
// expects instead of the stdout it uses in production.
func tempOutput(t *testing.T) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "logspine-out-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// readOutput reads back everything written to f's underlying file.
func readOutput(t *testing.T, f *os.File) string {
	t.Helper()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", f.Name(), err)
	}
	return string(data)
}

func TestRunVersionPrintsVersionAndReturnsNil(t *testing.T) {
	out := tempOutput(t)
	if err := run([]string{"-version"}, out); err != nil {
		t.Fatalf("run(-version): %v", err)
	}
	got := readOutput(t, out)
	if !strings.Contains(got, "logspine") {
		t.Fatalf("output = %q, want it to mention logspine", got)
	}
}

func TestRunOnceSucceedsAndReportsEveryStream(t *testing.T) {
	dir := t.TempDir()
	out := tempOutput(t)
	args := []string{"-once", "-dir", dir, "-streams", "a,b"}
	if err := run(args, out); err != nil {
		t.Fatalf("run(-once): %v", err)
	}

	got := readOutput(t, out)
	if !strings.Contains(got, "ONCE_OK") {
		t.Fatalf("output = %q, want it to contain ONCE_OK", got)
	}

	streamLines := 0
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "stream=") {
			streamLines++
		}
	}
	if streamLines != 2 {
		t.Fatalf("output has %d stream= lines, want 2 (one per configured stream):\n%s", streamLines, got)
	}
}

func TestRunRejectsInvalidArguments(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"empty streams flag", []string{"-dir", t.TempDir(), "-streams", ""}},
		{"zero segment max bytes", []string{"-dir", t.TempDir(), "-segment-max-bytes", "0"}},
		{"negative segment max bytes", []string{"-dir", t.TempDir(), "-segment-max-bytes", "-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := tempOutput(t)
			if err := run(tc.args, out); err == nil {
				t.Fatalf("run(%v) = nil, want an error", tc.args)
			}
		})
	}
}

func TestSplitStreamsHandlesRaggedInput(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"trailing comma", "a,b,", []string{"a", "b"}},
		{"surrounding and internal spaces", " a , b ", []string{"a", "b"}},
		{"all empty entries", " , , ", nil},
		{"empty string", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitStreams(tc.raw)
			if len(got) != len(tc.want) {
				t.Fatalf("splitStreams(%q) = %v, want %v", tc.raw, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("splitStreams(%q)[%d] = %q, want %q", tc.raw, i, got[i], tc.want[i])
				}
			}
		})
	}
}
