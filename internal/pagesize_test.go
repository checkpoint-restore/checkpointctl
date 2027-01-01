// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestPageSizeHint(t *testing.T) {
	tests := []struct {
		err  error
		hint bool
	}{
		{fmt.Errorf("%w: pagemap-1.img describes 8192 payload bytes, but pages-1.img contains 4096", io.ErrUnexpectedEOF), true},
		{errors.New("pagemap-1.img entry 2: address 0x105000 is not page-aligned"), true},
		{errors.New("pagemap-1.img entry 5: entries are not sorted or overlap"), true},
		{errors.New("pagemap-1.img entry 1: block size 8192 conflicts with inventory block size 4096"), true},
		{errors.New("pagemap-1.img entry 1: block 0 size 5000 exceeds its uncompressed size 4096"), true},
		// A truncated pagemap image is not caused by the page size.
		{fmt.Errorf("decode pagemap-1.img: %w", io.ErrUnexpectedEOF), false},
		{errors.New("open pages image pages-1.img: no such file or directory"), false},
	}
	for _, test := range tests {
		got := PageSizeHint(test.err, 4096)
		if !errors.Is(got, test.err) {
			t.Fatalf("PageSizeHint(%q) does not wrap the error: %v", test.err, got)
		}
		if hint := strings.Contains(got.Error(), "use --page-size"); hint != test.hint {
			t.Fatalf("PageSizeHint(%q) = %q, hint expected: %v", test.err, got, test.hint)
		}
	}

	PageSize = 8192
	defer func() { PageSize = 0 }()
	got := PageSizeHint(errors.New("address 0x105000 is not page-aligned"), 8192).Error()
	if !strings.Contains(got, "--page-size 8192 may not match the checkpoint") || strings.Contains(got, "use --page-size") {
		t.Fatalf("a wrong --page-size should be named: %q", got)
	}
}

func TestValidPageSize(t *testing.T) {
	for size, want := range map[uint64]bool{
		0: false, 1024: false, 4096: true, 12288: false, 16384: true, 65536: true, 4 << 20: true, 8 << 20: false, 1 << 32: false,
	} {
		if got := ValidPageSize(size); got != want {
			t.Fatalf("ValidPageSize(%d) = %v, want %v", size, got, want)
		}
	}
}
