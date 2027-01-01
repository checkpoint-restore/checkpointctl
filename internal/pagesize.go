// SPDX-License-Identifier: Apache-2.0

package internal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/checkpoint-restore/go-criu/v8/crit"
	"github.com/checkpoint-restore/go-criu/v8/crit/images/mm"
	"github.com/checkpoint-restore/go-criu/v8/crit/images/pagemap"
)

const (
	// atNull ends the auxiliary vector, and atPageSz is AT_PAGESZ, the
	// entry that holds the page size.
	atNull   = 0
	atPageSz = 6

	// MinPageSize and MaxPageSize are the page sizes accepted from
	// --page-size, the memory images and AT_PAGESZ.
	MinPageSize = 4 << 10
	MaxPageSize = 4 << 20
)

// ValidPageSize reports whether size is a power of 2 between MinPageSize and
// MaxPageSize.
func ValidPageSize(size uint64) bool {
	return size >= MinPageSize && size <= MaxPageSize && size&(size-1) == 0
}

type pageSizeResult struct {
	size int
	err  error
}

// pageSizes keeps the page size of each process, so that a warning is
// printed only once when the memory of a process is read more than once.
var pageSizes = map[string]pageSizeResult{}

// CheckpointPageSize returns the page size to read the memory of process pid
// with: --page-size if it is set, else the page size calculated from the
// pagemap and pages images, else AT_PAGESZ from the auxiliary vector that
// CRIU saves in mm-<pid>.img, else the host page size. A process in the
// container can change its AT_PAGESZ, but not the images that CRIU writes.
func CheckpointPageSize(checkpointDir string, pid uint32) (int, error) {
	key := fmt.Sprintf("%s/%d", checkpointDir, pid)
	if result, ok := pageSizes[key]; ok {
		return result.size, result.err
	}
	size, err := checkpointPageSize(checkpointDir, pid)
	pageSizes[key] = pageSizeResult{size, err}
	return size, err
}

func checkpointPageSize(checkpointDir string, pid uint32) (int, error) {
	calculated := imagePageSize(checkpointDir, pid)

	if PageSize != 0 {
		if calculated != 0 && PageSize != calculated {
			return 0, fmt.Errorf("--page-size %d does not match the checkpoint: the memory images of process %d have pages of %d bytes",
				PageSize, pid, calculated)
		}
		return PageSize, nil
	}

	saved, hasSaved := savedPageSize(checkpointDir, pid)
	if calculated != 0 {
		if hasSaved && saved != uint64(calculated) {
			fmt.Fprintf(os.Stderr, "Warning: %s: AT_PAGESZ %d of process %d differs from the page size %d of its memory images, using %d\n",
				checkpointName(checkpointDir), saved, pid, calculated, calculated)
		}
		return calculated, nil
	}
	if hasSaved {
		if ValidPageSize(saved) {
			return int(saved), nil
		}
		fmt.Fprintf(os.Stderr, "Warning: %s: ignoring AT_PAGESZ %d of process %d, using the host page size %d\n",
			checkpointName(checkpointDir), saved, pid, os.Getpagesize())
	}
	return os.Getpagesize(), nil
}

// imagePageSize calculates the page size from the images that CRIU wrote
// for process pid. For compressed pages it is the block size from
// inventory.img divided by pages_per_block. Uncompressed pages are stored
// without gaps, so it is the size of the pages image divided by the number
// of pages in it. It returns 0 if the images don't give a valid page size.
func imagePageSize(checkpointDir string, pid uint32) int {
	f, err := os.Open(filepath.Join(checkpointDir, fmt.Sprintf("pagemap-%d.img", pid)))
	if err != nil {
		return 0
	}
	defer f.Close()

	img, err := crit.New(f, nil, "", false, false).Decode(&pagemap.PagemapHead{})
	if err != nil || img.Magic != "PAGEMAP" || len(img.Entries) < 2 {
		return 0
	}
	head, ok := img.Entries[0].Message.(*pagemap.PagemapHead)
	if !ok || head == nil {
		return 0
	}

	var pages uint64
	for _, e := range img.Entries[1:] {
		entry, ok := e.Message.(*pagemap.PagemapEntry)
		if !ok || entry == nil {
			return 0
		}
		if blocks := entry.GetBlocks(); blocks != nil {
			info, err := crit.ReadCompressionInfo(checkpointDir)
			if err != nil {
				return 0
			}
			return validPageSize(uint64(info.BlockSizeBytes), uint64(blocks.GetPagesPerBlock()))
		}
		if crit.EffectivePagemapFlags(entry)&crit.PagemapPresent != 0 {
			pages += crit.PagemapPageCount(entry)
		}
	}

	size, ok := pagesImageSize(checkpointDir, head.GetPagesId())
	if !ok || size <= 0 {
		return 0
	}
	return validPageSize(uint64(size), pages)
}

// validPageSize returns bytes/pages if it is a valid page size, else 0.
func validPageSize(bytes, pages uint64) int {
	if pages == 0 || bytes%pages != 0 || !ValidPageSize(bytes/pages) {
		return 0
	}
	return int(bytes / pages)
}

// savedPageSize returns AT_PAGESZ from the auxiliary vector saved in
// mm-<pid>.img.
func savedPageSize(checkpointDir string, pid uint32) (uint64, bool) {
	f, err := os.Open(filepath.Join(checkpointDir, fmt.Sprintf("mm-%d.img", pid)))
	if err != nil {
		return 0, false
	}
	defer f.Close()

	img, err := crit.New(f, nil, "", false, false).Decode(&mm.MmEntry{})
	if err != nil || img.Magic != "MM" || len(img.Entries) == 0 {
		return 0, false
	}

	// AT_PAGESZ is not guaranteed to be the page size of the kernel that
	// created the checkpoint. Any process can replace its saved auxiliary
	// vector with prctl(PR_SET_MM_MAP), and a process with CAP_SYS_RESOURCE
	// also with prctl(PR_SET_MM_AUXV). The kernel does not check the new
	// content. The kernel sets AT_PAGESZ to ELF_EXEC_PAGESIZE at exec time.
	// A process that was not started by binfmt_elf can have no AT_PAGESZ.
	entry, ok := img.Entries[0].Message.(*mm.MmEntry)
	if !ok {
		return 0, false
	}
	auxv := entry.GetMmSavedAuxv()
	for i := 0; i+1 < len(auxv) && auxv[i] != atNull; i += 2 {
		if auxv[i] == atPageSz {
			return auxv[i+1], true
		}
	}
	return 0, false
}

// NewMemoryReader creates a memory reader for process pid that uses the page
// size from CheckpointPageSize. The page size is returned for PageSizeHint.
func NewMemoryReader(checkpointDir string, pid uint32) (*crit.MemoryReader, int, error) {
	size, err := CheckpointPageSize(checkpointDir, pid)
	if err != nil {
		return nil, 0, err
	}
	mr, err := crit.NewMemoryReader(checkpointDir, pid, size)
	if err != nil {
		return nil, size, PageSizeHint(err, size)
	}
	return mr, size, nil
}

// pageSizeErrors are errors of the memory reader that a wrong page size
// causes.
var pageSizeErrors = []string{
	"is not page-aligned",
	"entries are not sorted or overlap",
	"conflicts with inventory block size",
	"exceeds its uncompressed size",
}

// PageSizeHint adds a pointer to --page-size to the errors a memory reader
// returns when the page size doesn't match the checkpoint.
func PageSizeHint(err error, pageSize int) error {
	if err == nil || !isPageSizeError(err) {
		return err
	}
	if PageSize != 0 {
		return fmt.Errorf("%w (--page-size %d may not match the checkpoint)", err, PageSize)
	}
	return fmt.Errorf("%w (read with a page size of %d bytes; if the checkpoint was taken on a system with a different page size, use --page-size)", err, pageSize)
}

func isPageSizeError(err error) bool {
	// Only a pages image that is shorter than its pagemap describes. Other
	// unexpected EOFs, like a truncated pagemap image, have other causes.
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return strings.Contains(err.Error(), "payload bytes, but")
	}
	for _, s := range pageSizeErrors {
		if strings.Contains(err.Error(), s) {
			return true
		}
	}
	return false
}
