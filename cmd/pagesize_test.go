// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	metadata "github.com/checkpoint-restore/checkpointctl/lib"
	"github.com/checkpoint-restore/go-criu/v8/crit"
	"github.com/checkpoint-restore/go-criu/v8/crit/images/pagemap"
	"google.golang.org/protobuf/proto"
)

// otherPageSize is a page size different from the host's, as on an arm64 or
// ppc64le system with 64 KiB pages reading an x86_64 checkpoint, or the
// other way round.
func otherPageSize() int {
	if pageSize == 65536 {
		return 4096
	}
	return 65536
}

// fixtureWithPageSize builds the test checkpoint as if it was taken on a
// system with the given page size.
func fixtureWithPageSize(t *testing.T, size int, options compressionFixtureOptions) *compressionFixture {
	t.Helper()

	hostPageSize := pageSize
	pageSize = size
	defer func() { pageSize = hostPageSize }()

	if options.blockPages == 0 {
		options.blockPages = 1
	}
	return newCompressionFixture(t, options)
}

// archiveWithPageSize builds the test checkpoint as if it was taken on a
// system with the given page size, with AT_PAGESZ saved if saved is set.
func archiveWithPageSize(t *testing.T, size int, saved bool) string {
	t.Helper()

	options := compressionFixtureOptions{}
	if saved {
		options.savedPageSize = size
	}
	return fixtureWithPageSize(t, size, options).archive(t)
}

// needleAddress is where memparse --search finds CROSS_BLOCK_NEEDLE in a
// test checkpoint with the given page size.
func needleAddress(size int) uint64 {
	return compressionBase + uint64(2*size-compressionEnvBytesBeforeBoundary) + uint64(len("CHECKPOINTCTL_TEST="))
}

// memorySize is what memparse prints for the 9 pages of the test checkpoint.
func memorySize(size int) string {
	return metadata.ByteToString(int64(9 * size))
}

func TestMemparseUsesCheckpointPageSize(t *testing.T) {
	size := otherPageSize()
	archive := archiveWithPageSize(t, size, true)

	out, err := compressionCommand(t, "memparse", archive)
	if err != nil {
		t.Fatalf("memparse: %v\n%s", err, out)
	}
	if !strings.Contains(out, memorySize(size)) {
		t.Fatalf("memparse should use the page size saved in the checkpoint (%s): %s", memorySize(size), out)
	}

	out, err = compressionCommand(t, "memparse", archive, "--pid=1")
	if err != nil {
		t.Fatalf("memparse --pid=1: %v\n%s", err, out)
	}
	// The arguments start 7 bytes before the end of the first page, so
	// "example" begins the row at the start of the second page.
	want := fmt.Sprintf("%016x  65 78 61 6d 70 6c 65", int(compressionBase)+size)
	if !strings.Contains(out, want) {
		t.Fatalf("memparse --pid=1 should show the arguments at %#x: %s", int(compressionBase)+size, out)
	}
}

func TestInspectUsesCheckpointPageSize(t *testing.T) {
	archive := archiveWithPageSize(t, otherPageSize(), true)

	out, err := compressionCommand(t, "inspect", archive, "--ps-tree-cmd", "--ps-tree-env")
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	for _, want := range []string{"demo --example", "CROSS_BLOCK_NEEDLE"} {
		if !strings.Contains(out, want) {
			t.Fatalf("inspect missing %q: %s", want, out)
		}
	}
}

func TestPageSizeFlag(t *testing.T) {
	size := otherPageSize()
	archive := archiveWithPageSize(t, size, false)

	out, err := compressionCommand(t, "memparse", archive, "--page-size="+strconv.Itoa(size))
	if err != nil {
		t.Fatalf("memparse --page-size: %v\n%s", err, out)
	}
	if !strings.Contains(out, memorySize(size)) {
		t.Fatalf("memparse --page-size should use the given page size (%s): %s", memorySize(size), out)
	}

	out, err = compressionCommand(t, "inspect", archive, "--ps-tree-cmd", "--page-size="+strconv.Itoa(size))
	if err != nil || !strings.Contains(out, "demo --example") {
		t.Fatalf("inspect --page-size: err=%v: %s", err, out)
	}
}

func TestPageSizeIsCalculatedFromImages(t *testing.T) {
	// Without AT_PAGESZ, the page size comes from the pagemap and pages
	// images, or from inventory.img for compressed pages.
	size := otherPageSize()
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			archive := fixtureWithPageSize(t, size, compressionFixtureOptions{compressed: compressed}).archive(t)

			out, err := compressionCommand(t, "memparse", archive)
			if err != nil || !strings.Contains(out, memorySize(size)) {
				t.Fatalf("memparse should use the page size of the images (%s): err=%v: %s", memorySize(size), err, out)
			}

			out, err = compressionCommand(t, "memparse", archive, "--pid=1", "--search=CROSS_BLOCK_NEEDLE")
			if err != nil {
				t.Fatalf("memparse --search: %v\n%s", err, out)
			}
			assertSearchRow(t, out, needleAddress(size), "CROSS_BLOCK_NEEDLE")
		})
	}
}

func TestSavedPageSizeDiffersFromImages(t *testing.T) {
	// AT_PAGESZ can be rewritten with prctl(PR_SET_MM_MAP), so the page size
	// of the images is used, with a warning.
	for _, saved := range []int{1024, 2 * pageSize, otherPageSize()} {
		t.Run(strconv.Itoa(saved), func(t *testing.T) {
			archive := fixtureWithPageSize(t, pageSize, compressionFixtureOptions{savedPageSize: saved}).archive(t)

			out, err := compressionCommand(t, "memparse", archive)
			if err != nil || !strings.Contains(out, memorySize(pageSize)) {
				t.Fatalf("memparse should use the page size of the images (%s): err=%v: %s", memorySize(pageSize), err, out)
			}
			want := fmt.Sprintf("AT_PAGESZ %d of process 1 differs from the page size %d", saved, pageSize)
			if !strings.Contains(out, want) {
				t.Fatalf("memparse should warn %q: %s", want, out)
			}

			out, err = compressionCommand(t, "memparse", archive, "--pid=1", "--search=CROSS_BLOCK_NEEDLE")
			if err != nil {
				t.Fatalf("memparse --search: %v\n%s", err, out)
			}
			assertSearchRow(t, out, needleAddress(pageSize), "CROSS_BLOCK_NEEDLE")
		})
	}
}

func TestTooSmallPageSizeIsDetected(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		t.Run(fmt.Sprintf("compressed=%v", compressed), func(t *testing.T) {
			archive := fixtureWithPageSize(t, 65536, compressionFixtureOptions{compressed: compressed}).archive(t)

			out, err := compressionCommand(t, "memparse", archive, "--pid=1",
				"--search=CROSS_BLOCK_NEEDLE", "--page-size=4096")
			if err == nil || !strings.Contains(out, "--page-size 4096 does not match the checkpoint") {
				t.Fatalf("expected a page size error, got err=%v: %s", err, out)
			}
		})
	}
}

func TestPageSizeWithUncompressedFirstEntry(t *testing.T) {
	// CRIU stores no block sizes for an entry if none of its blocks can be
	// compressed. Remove the first entry, so that such an entry comes first.
	fixture := fixtureWithPageSize(t, pageSize, compressionFixtureOptions{compressed: true, savedPageSize: 2 * pageSize})
	payload := int(fixture.entries[0].GetBlocks().GetTotalPayloadSize())
	offset := (payload + pageSize - 1) / pageSize * pageSize
	fixture.entries = fixture.entries[1:]
	fixture.files["checkpoint/pages-1.img"] = fixture.files["checkpoint/pages-1.img"][offset:]

	out, err := compressionCommand(t, "memparse", fixture.archive(t))
	if err != nil || !strings.Contains(out, metadata.ByteToString(int64(4*pageSize))) {
		t.Fatalf("memparse should use the page size of the images: err=%v: %s", err, out)
	}
}

func TestPageSizeIgnoresParentPages(t *testing.T) {
	// Pages of an incremental dump that are in the parent checkpoint are not
	// in the pages image, so they must not be counted.
	fixture := fixtureWithPageSize(t, pageSize, compressionFixtureOptions{savedPageSize: 2 * pageSize})
	fixture.entries = append(fixture.entries, &pagemap.PagemapEntry{
		Vaddr:         proto.Uint64(compressionBase + uint64(16*pageSize)),
		CompatNrPages: proto.Uint32(3),
		NrPages:       proto.Uint64(3),
		Flags:         proto.Uint32(uint32(crit.PagemapParent)),
	})

	out, err := compressionCommand(t, "memparse", fixture.archive(t))
	if err != nil {
		t.Fatalf("memparse: %v\n%s", err, out)
	}
	want := fmt.Sprintf("AT_PAGESZ %d of process 1 differs from the page size %d", 2*pageSize, pageSize)
	if !strings.Contains(out, want) {
		t.Fatalf("memparse should warn %q: %s", want, out)
	}
}

func TestPageSizeMismatchHint(t *testing.T) {
	// A 4 KiB checkpoint read with 64 KiB pages.
	for _, compressed := range []bool{false, true} {
		archive := fixtureWithPageSize(t, 4096, compressionFixtureOptions{compressed: compressed}).archive(t)

		out, err := compressionCommand(t, "memparse", archive, "--page-size=65536")
		want := "--page-size 65536 does not match the checkpoint: the memory images of process 1 have pages of 4096 bytes"
		if err == nil || !strings.Contains(out, want) {
			t.Fatalf("compressed=%v: expected a page size error, got err=%v: %s", compressed, err, out)
		}
	}

	// Without the pages image, the page size can't be calculated, and the
	// saved AT_PAGESZ is used.
	fixture := fixtureWithPageSize(t, 4096, compressionFixtureOptions{savedPageSize: 65536})
	delete(fixture.files, "checkpoint/pages-1.img")

	out, err := compressionCommand(t, "memparse", fixture.archive(t))
	if err == nil || !strings.Contains(out, "read with a page size of 65536 bytes") || !strings.Contains(out, "use --page-size") {
		t.Fatalf("expected a page size hint, got err=%v: %s", err, out)
	}
}

func TestInvalidSavedPageSizeFallsBack(t *testing.T) {
	// Without the pages image, a saved value out of range is ignored and
	// the host page size is used.
	fixture := newCompressionFixture(t, compressionFixtureOptions{blockPages: 1, savedPageSize: 1024})
	delete(fixture.files, "checkpoint/pages-1.img")

	out, err := compressionCommand(t, "memparse", fixture.archive(t))
	if err != nil {
		t.Fatalf("memparse: %v\n%s", err, out)
	}
	if !strings.Contains(out, "ignoring AT_PAGESZ 1024") || !strings.Contains(out, memorySize(pageSize)) {
		t.Fatalf("memparse should warn and use the host page size (%s): %s", memorySize(pageSize), out)
	}
}

func TestMissingMMImageFallsBack(t *testing.T) {
	// Reading memory only needs the pagemap and pages images.
	fixture := newCompressionFixture(t, compressionFixtureOptions{blockPages: 1})
	delete(fixture.files, "checkpoint/mm-1.img")

	out, err := compressionCommand(t, "memparse", fixture.archive(t), "--pid=1", "--search=CROSS_BLOCK_NEEDLE")
	if err != nil {
		t.Fatalf("memparse --search without mm-1.img: %v\n%s", err, out)
	}
	assertSearchRow(t, out, needleAddress(pageSize), "CROSS_BLOCK_NEEDLE")
}

func TestDiffWarnsOncePerCheckpoint(t *testing.T) {
	archiveA := fixtureWithPageSize(t, pageSize, compressionFixtureOptions{savedPageSize: 1024}).archive(t)
	archiveB := fixtureWithPageSize(t, pageSize, compressionFixtureOptions{savedPageSize: 1024}).archive(t)

	out, err := compressionCommand(t, "diff", archiveA, archiveB, "--ps-tree-cmd", "--ps-tree-env")
	if err != nil {
		t.Fatalf("diff: %v\n%s", err, out)
	}
	for _, archive := range []string{archiveA, archiveB} {
		if n := strings.Count(out, "Warning: "+archive+": AT_PAGESZ 1024"); n != 1 {
			t.Fatalf("expected one warning for %s, got %d: %s", archive, n, out)
		}
	}
}

func TestPageSizeFlagRejectsInvalidValues(t *testing.T) {
	archive := archiveWithPageSize(t, pageSize, true)

	for _, value := range []string{"3000", "12288", "-4096", "1", "2048", "8388608"} {
		for _, command := range []string{"memparse", "inspect", "diff"} {
			args := []string{command, archive}
			if command == "diff" {
				args = append(args, archive)
			}
			out, err := compressionCommand(t, append(args, "--page-size="+value)...)
			if err == nil || !strings.Contains(out, "power of 2") {
				t.Fatalf("%s --page-size=%s: expected an error, got err=%v: %s", command, value, err, out)
			}
		}
	}
}
