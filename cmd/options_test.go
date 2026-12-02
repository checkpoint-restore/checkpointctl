// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidFormatRejectedBeforeReadingArchives(t *testing.T) {
	saved := *format
	t.Cleanup(func() { *format = saved })
	*format = "bogus"

	missing := filepath.Join(t.TempDir(), "missing.tar")

	tests := map[string]func() error{
		"inspect": func() error { return inspect(nil, []string{missing}) },
		"diff":    func() error { return diff(nil, []string{missing, missing}) },
	}

	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			err := run()
			if err == nil || !strings.Contains(err.Error(), "invalid output format: bogus") {
				t.Fatalf("expected invalid output format error, got %v", err)
			}
		})
	}
}
