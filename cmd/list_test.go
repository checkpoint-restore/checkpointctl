// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeListFixture(t *testing.T, path, podName, containerName string) {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"name":             containerName,
		"createdTime":      "2026-12-19T10:00:00Z",
		"checkpointedTime": "2026-12-19T10:05:00Z",
		"restored":         false,
	})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := json.Marshal(map[string]any{
		"annotations": map[string]string{
			"io.container.manager":         "cri-o",
			"io.kubernetes.container.name": containerName,
			"io.kubernetes.pod.name":       podName,
			"io.kubernetes.pod.namespace":  "default",
			"io.kubernetes.cri-o.Metadata": `{"name":"` + containerName + `"}`,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeCheckpointArchive(t, path, map[string][]byte{
		"config.dump": cfg,
		"spec.dump":   spec,
	})
}

func captureListOutput(t *testing.T, args []string) (string, error) {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() {
		os.Stdout = origStdout
	}()

	runErr := list(nil, args)
	_ = w.Close()
	os.Stdout = origStdout

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return buf.String(), runErr
}

func TestListLiteralSpecialCharacterDirectories(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		name        string
		dir         string
		siblingDir  string
		archive     string
		siblingArch string
		pod         string
		siblingPod  string
	}{
		{
			name:        "closed-bracket",
			dir:         "run[1]",
			siblingDir:  "run1",
			archive:     "checkpoint-bracket.tar",
			siblingArch: "checkpoint-sibling.tar",
			pod:         "pod-bracket",
			siblingPod:  "pod-sibling",
		},
		{
			name:        "unclosed-bracket",
			dir:         "run[",
			siblingDir:  "runX",
			archive:     "checkpoint-open.tar",
			siblingArch: "checkpoint-open-sibling.tar",
			pod:         "pod-open",
			siblingPod:  "pod-open-sibling",
		},
		{
			name:        "asterisk",
			dir:         "run*",
			siblingDir:  "runA",
			archive:     "checkpoint-star.tar",
			siblingArch: "checkpoint-star-sibling.tar",
			pod:         "pod-star",
			siblingPod:  "pod-star-sibling",
		},
		{
			name:        "question-mark",
			dir:         "run?",
			siblingDir:  "run2",
			archive:     "checkpoint-qmark.tar",
			siblingArch: "checkpoint-qmark-sibling.tar",
			pod:         "pod-qmark",
			siblingPod:  "pod-qmark-sibling",
		},
	}

	plainDir := filepath.Join(base, "plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, filepath.Join(plainDir, "checkpoint-plain.tar"), "pod-plain", "ctr-plain")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			targetDir := filepath.Join(base, tc.dir)
			siblingDir := filepath.Join(base, tc.siblingDir)
			for _, dir := range []string{targetDir, siblingDir} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			writeListFixture(t, filepath.Join(targetDir, tc.archive), tc.pod, "ctr-"+tc.name)
			writeListFixture(t, filepath.Join(targetDir, "ignored.tar"), "pod-ignored", "ctr-ignored")
			writeListFixture(t, filepath.Join(siblingDir, tc.siblingArch), tc.siblingPod, "ctr-sib-"+tc.name)

			out, err := captureListOutput(t, []string{targetDir})
			if err != nil {
				t.Fatalf("list(%q) returned unexpected error: %v", targetDir, err)
			}
			if !strings.Contains(out, tc.archive) || !strings.Contains(out, tc.pod) {
				t.Fatalf("expected requested archive %s in output, got:\n%s", tc.archive, out)
			}
			if strings.Contains(out, tc.siblingArch) || strings.Contains(out, tc.siblingPod) {
				t.Fatalf("unexpected sibling archive %s substituted into output:\n%s", tc.siblingArch, out)
			}
			if strings.Contains(out, "ignored.tar") {
				t.Fatalf("unexpected non-checkpoint file in output:\n%s", out)
			}
		})
	}

	plainOut, err := captureListOutput(t, []string{plainDir})
	if err != nil {
		t.Fatalf("list(%q) returned unexpected error: %v", plainDir, err)
	}
	if !strings.Contains(plainOut, "checkpoint-plain.tar") {
		t.Fatalf("expected plain control archive in output, got:\n%s", plainOut)
	}
}

func TestListMultipleMissingAndOrdering(t *testing.T) {
	base := t.TempDir()
	dirA := filepath.Join(base, "a[0]")
	dirB := filepath.Join(base, "b")
	missingDir := filepath.Join(base, "does-not-exist")
	for _, dir := range []string{dirA, dirB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scrambled := []string{
		"14", "03", "19", "07", "00", "11", "05", "18", "02", "16",
		"09", "01", "13", "06", "17", "10", "04", "15", "08", "12",
	}
	for _, id := range scrambled {
		name := "checkpoint-" + id + ".tar"
		writeListFixture(t, filepath.Join(dirA, name), "pod-"+id, "ctr-"+id)
	}
	writeListFixture(t, filepath.Join(dirB, "checkpoint-20.tar"), "pod-20", "ctr-20")

	out, err := captureListOutput(t, []string{missingDir})
	if err != nil {
		t.Fatalf("expected nil error for missing dir, got: %v", err)
	}
	if !strings.Contains(out, "No checkpoints found") {
		t.Fatalf("expected No checkpoints found for missing dir, got:\n%s", out)
	}

	origDefault := defaultCheckpointPath
	defaultCheckpointPath = missingDir
	t.Cleanup(func() { defaultCheckpointPath = origDefault })
	defaultOut, err := captureListOutput(t, nil)
	if err != nil {
		t.Fatalf("expected nil error for missing default dir, got: %v", err)
	}
	if !strings.Contains(defaultOut, "No checkpoints found") {
		t.Fatalf("expected No checkpoints found for missing default dir, got:\n%s", defaultOut)
	}

	multiOut, err := captureListOutput(t, []string{dirA + string(os.PathSeparator), missingDir, dirB})
	if err != nil {
		t.Fatalf("unexpected error for multiple paths: %v", err)
	}
	expectedHeading := "Listing checkpoints in path: " + dirA + string(os.PathSeparator)
	if !strings.Contains(multiOut, expectedHeading) {
		t.Fatalf("expected verbatim heading %q, got:\n%s", expectedHeading, multiOut)
	}
	prevIdx := -1
	for i := range 21 {
		id := strings.Repeat("0", 2-len(itoa(i))) + itoa(i)
		archive := "checkpoint-" + id + ".tar"
		idx := strings.Index(multiOut, archive)
		if idx < 0 {
			t.Fatalf("missing archive %s in output:\n%s", archive, multiOut)
		}
		if idx <= prevIdx {
			t.Fatalf("archive %s (idx %d) appeared out of sorted order (prev %d):\n%s", archive, idx, prevIdx, multiOut)
		}
		prevIdx = idx
	}

	defaultWithSlash := dirB + string(os.PathSeparator)
	defaultCheckpointPath = defaultWithSlash
	defaultFoundOut, err := captureListOutput(t, nil)
	if err != nil {
		t.Fatalf("unexpected error for default path with trailing slash: %v", err)
	}
	expectedDefaultHeading := "Listing checkpoints in path: " + defaultWithSlash
	if !strings.Contains(defaultFoundOut, expectedDefaultHeading) {
		t.Fatalf("expected verbatim default heading %q, got:\n%s", expectedDefaultHeading, defaultFoundOut)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [4]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func TestListContinuesPastUnreadablePaths(t *testing.T) {
	base := t.TempDir()
	validDir := filepath.Join(base, "valid")
	if err := os.MkdirAll(validDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, filepath.Join(validDir, "checkpoint-good.tar"), "pod-good", "ctr-good")

	badFile1 := filepath.Join(base, "not-a-dir-1")
	badFile2 := filepath.Join(base, "not-a-dir-2")
	for _, f := range []string{badFile1, badFile2} {
		if err := os.WriteFile(f, []byte("plain file"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "valid-then-file", args: []string{validDir, badFile1}},
		{name: "file-then-valid", args: []string{badFile1, validDir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := captureListOutput(t, tc.args)
			if err == nil {
				t.Fatalf("expected error for non-directory path in %v, got nil", tc.args)
			}
			if !strings.Contains(err.Error(), badFile1+": not a directory") {
				t.Fatalf("expected error %q, got: %v", badFile1+": not a directory", err)
			}
			if !strings.Contains(out, "checkpoint-good.tar") || !strings.Contains(out, "pod-good") {
				t.Fatalf("expected valid checkpoint row despite bad path, got:\n%s", out)
			}
		})
	}

	out, err := captureListOutput(t, []string{badFile1, badFile2})
	if err == nil {
		t.Fatal("expected joined error for two bad paths, got nil")
	}
	if !strings.Contains(err.Error(), badFile1) || !strings.Contains(err.Error(), badFile2) {
		t.Fatalf("expected joined error to mention both bad paths, got: %v", err)
	}
	if joined, ok := err.(interface{ Unwrap() []error }); !ok || len(joined.Unwrap()) != 2 {
		t.Fatalf("expected errors.Join with 2 errors, got: %T (%v)", err, err)
	}
	if strings.Contains(out, "No checkpoints found") {
		t.Fatalf("unexpected No checkpoints found when all paths errored, got:\n%s", out)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("did not expect ErrNotExist for regular files: %v", err)
	}
}

func TestListCleansSymlinkDotDotPathOnce(t *testing.T) {
	top := t.TempDir()
	realSub := filepath.Join(top, "real", "sub")
	realD := filepath.Join(top, "real", "d")
	targetDir := filepath.Join(top, "d")
	for _, dir := range []string{realSub, realD, targetDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realSub, filepath.Join(top, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	writeListFixture(t, filepath.Join(realD, "checkpoint-real-d.tar"), "pod-real-d", "ctr-real-d")
	writeListFixture(t, filepath.Join(targetDir, "checkpoint-clean-d.tar"), "pod-clean-d", "ctr-clean-d")

	rawPath := top + string(os.PathSeparator) + "link" + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "d"
	out, err := captureListOutput(t, []string{rawPath})
	if err != nil {
		t.Fatalf("list(%q) returned unexpected error: %v", rawPath, err)
	}
	if !strings.Contains(out, "checkpoint-clean-d.tar") || !strings.Contains(out, "pod-clean-d") {
		t.Fatalf("expected cleaned path archive checkpoint-clean-d.tar in output, got:\n%s", out)
	}
	if strings.Contains(out, "checkpoint-real-d.tar") || strings.Contains(out, "pod-real-d") {
		t.Fatalf("unexpected symlink-target sibling checkpoint-real-d.tar in output:\n%s", out)
	}
}

func TestListRejectsFIFOWithoutBlocking(t *testing.T) {
	base := t.TempDir()
	validDir := filepath.Join(base, "valid")
	if err := os.MkdirAll(validDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, filepath.Join(validDir, "checkpoint-good.tar"), "pod-good", "ctr-good")

	fifoPath := filepath.Join(base, "named-pipe")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo failed: %v", err)
	}

	type result struct {
		out string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := captureListOutput(t, []string{fifoPath, validDir})
		ch <- result{out: out, err: err}
	}()

	select {
	case res := <-ch:
		if res.err == nil || !strings.Contains(res.err.Error(), fifoPath+": not a directory") {
			t.Fatalf("expected %q error, got: %v", fifoPath+": not a directory", res.err)
		}
		if !strings.Contains(res.out, "checkpoint-good.tar") {
			t.Fatalf("expected valid checkpoint row alongside FIFO error, got:\n%s", res.out)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("list(%q) blocked on FIFO instead of returning not a directory", fifoPath)
	}
}

func TestListFollowsSymlinkToDirectory(t *testing.T) {
	base := t.TempDir()
	targetDir := filepath.Join(base, "real-dir")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, filepath.Join(targetDir, "checkpoint-link.tar"), "pod-link", "ctr-link")

	linkPath := filepath.Join(base, "symlink-dir")
	if err := os.Symlink(targetDir, linkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	out, err := captureListOutput(t, []string{linkPath + string(os.PathSeparator)})
	if err != nil {
		t.Fatalf("list(%q) returned unexpected error: %v", linkPath, err)
	}
	if !strings.Contains(out, "Listing checkpoints in path: "+linkPath+string(os.PathSeparator)) {
		t.Fatalf("expected verbatim symlink heading, got:\n%s", out)
	}
	if !strings.Contains(out, "checkpoint-link.tar") {
		t.Fatalf("expected checkpoint through symlink dir, got:\n%s", out)
	}
}

func TestListUnreadableDirectoryContinues(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("skipping permission test when running as root")
	}

	base := t.TempDir()
	validDir := filepath.Join(base, "valid")
	lockedDir := filepath.Join(base, "locked")
	for _, dir := range []string{validDir, lockedDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeListFixture(t, filepath.Join(validDir, "checkpoint-good.tar"), "pod-good", "ctr-good")
	if err := os.Chmod(lockedDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(lockedDir, 0o755)
	})

	if _, err := os.Stat(lockedDir); err != nil {
		t.Fatalf("expected os.Stat(%q) to succeed before testing os.Open failure: %v", lockedDir, err)
	}

	out, err := captureListOutput(t, []string{lockedDir, validDir})
	if err == nil {
		t.Fatalf("expected permission error for %q, got nil", lockedDir)
	}
	if !strings.Contains(err.Error(), lockedDir) {
		t.Fatalf("expected error to mention %q, got: %v", lockedDir, err)
	}
	if !strings.Contains(out, "checkpoint-good.tar") {
		t.Fatalf("expected valid checkpoint row alongside permission error, got:\n%s", out)
	}
}
