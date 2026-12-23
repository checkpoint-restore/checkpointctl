// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeBuildah records every buildah call and fails the subcommand in failOn.
type fakeBuildah struct {
	calls  [][]string
	failOn string
}

func (f *fakeBuildah) run(args ...string) (string, error) {
	f.calls = append(f.calls, args)
	if len(args) > 0 && args[0] == f.failOn {
		return "", errors.New("simulated failure")
	}
	if len(args) > 0 && args[0] == "from" {
		return "working-container\n", nil
	}
	return "", nil
}

func (f *fakeBuildah) subcommands() []string {
	var names []string
	for _, call := range f.calls {
		names = append(names, call[0])
	}
	return names
}

func useFakeBuildah(t *testing.T, failOn string) *fakeBuildah {
	t.Helper()
	fake := &fakeBuildah{failOn: failOn}
	orig := runBuildah
	runBuildah = fake.run
	t.Cleanup(func() { runBuildah = orig })
	return fake
}

func writeCheckpointArchive(t *testing.T) string {
	t.Helper()
	var entries []testTarEntry
	for _, name := range []string{"config.dump", "spec.dump"} {
		body, err := os.ReadFile(filepath.Join("..", "test", "data", name))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, regular(name, string(body)))
	}
	archive := filepath.Join(t.TempDir(), "checkpoint.tar")
	writeOrderedTestArchive(t, archive, entries)
	return archive
}

func TestCreateImageFromCheckpointSetsAnnotations(t *testing.T) {
	fake := useFakeBuildah(t, "")

	builder := NewImageBuilder("localhost/test:latest", writeCheckpointArchive(t))
	if err := builder.CreateImageFromCheckpoint(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"from", "add", "config", "commit", "rm"}
	if got := fake.subcommands(); !slices.Equal(got, want) {
		t.Fatalf("buildah calls = %v, want %v", got, want)
	}

	config := strings.Join(fake.calls[2], " ")
	if !strings.Contains(config, "--annotation org.criu.checkpoint.engine.name=Podman") {
		t.Errorf("engine annotation missing from %q", config)
	}
	if n := strings.Count(config, "--annotation"); n != 8 {
		t.Errorf("got %d annotations, want 8: %q", n, config)
	}
}

func TestCreateImageFromCheckpointStopsWhenAnnotationsFail(t *testing.T) {
	fake := useFakeBuildah(t, "config")

	builder := NewImageBuilder("localhost/test:latest", writeCheckpointArchive(t))
	err := builder.CreateImageFromCheckpoint(context.Background())
	if err == nil {
		t.Fatal("expected an error when the annotations cannot be set")
	}

	// The image must not be committed without its annotations, and the
	// working container must still be removed.
	want := []string{"from", "add", "config", "rm"}
	if got := fake.subcommands(); !slices.Equal(got, want) {
		t.Fatalf("buildah calls = %v, want %v", got, want)
	}
}

func TestCreateImageFromCheckpointRejectsArchiveBeforeBuildah(t *testing.T) {
	fake := useFakeBuildah(t, "")

	archive := filepath.Join(t.TempDir(), "not-a-checkpoint.tar")
	writeOrderedTestArchive(t, archive, []testTarEntry{regular("hello.txt", "hello")})

	builder := NewImageBuilder("localhost/test:latest", archive)
	if err := builder.CreateImageFromCheckpoint(context.Background()); err == nil {
		t.Fatal("expected an error for an archive without checkpoint metadata")
	}
	if len(fake.calls) != 0 {
		t.Fatalf("buildah should not run for an invalid archive, got %v", fake.calls)
	}
}
