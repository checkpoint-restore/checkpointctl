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
	"testing"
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
	writeListFixture(t, filepath.Join(dirA, "checkpoint-b.tar"), "pod-b", "ctr-b")
	writeListFixture(t, filepath.Join(dirA, "checkpoint-a.tar"), "pod-a", "ctr-a")
	writeListFixture(t, filepath.Join(dirB, "checkpoint-c.tar"), "pod-c", "ctr-c")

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

	multiOut, err := captureListOutput(t, []string{dirA, missingDir, dirB})
	if err != nil {
		t.Fatalf("unexpected error for multiple paths: %v", err)
	}
	idxA := strings.Index(multiOut, "checkpoint-a.tar")
	idxB := strings.Index(multiOut, "checkpoint-b.tar")
	idxC := strings.Index(multiOut, "checkpoint-c.tar")
	if idxA < 0 || idxB < 0 || idxC < 0 || idxA >= idxB || idxB >= idxC {
		t.Fatalf("expected ordered checkpoint-a, checkpoint-b, checkpoint-c in output, got:\n%s", multiOut)
	}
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
			if !strings.Contains(err.Error(), badFile1) {
				t.Fatalf("expected error to mention %s, got: %v", badFile1, err)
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
