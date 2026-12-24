// SPDX-License-Identifier: Apache-2.0

// Command set-pagesize changes AT_PAGESZ in the auxiliary vector saved in a
// CRIU mm image, for the page size tests.
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/checkpoint-restore/go-criu/v8/crit"
	"github.com/checkpoint-restore/go-criu/v8/crit/images/mm"
)

const atPageSz = 6

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "Usage: set-pagesize MM_IMAGE SIZE|remove")
		os.Exit(1)
	}
	if err := setPageSize(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func setPageSize(path, value string) error {
	remove := value == "remove"
	var size uint64
	if !remove {
		var err error
		if size, err = strconv.ParseUint(value, 10, 64); err != nil {
			return err
		}
	}

	in, err := os.Open(path)
	if err != nil {
		return err
	}
	img, err := crit.New(in, nil, "", false, false).Decode(&mm.MmEntry{})
	in.Close()
	if err != nil {
		return err
	}
	if img.Magic != "MM" || len(img.Entries) == 0 {
		return fmt.Errorf("%s is not an mm image", path)
	}

	entry := img.Entries[0].Message.(*mm.MmEntry)
	var auxv []uint64
	found := false
	for i := 0; i+1 < len(entry.MmSavedAuxv); i += 2 {
		if entry.MmSavedAuxv[i] != atPageSz {
			auxv = append(auxv, entry.MmSavedAuxv[i], entry.MmSavedAuxv[i+1])
			continue
		}
		found = true
		if !remove {
			auxv = append(auxv, atPageSz, size)
		}
	}
	if !found {
		return fmt.Errorf("%s has no AT_PAGESZ", path)
	}
	entry.MmSavedAuxv = auxv

	tmp := path + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = crit.New(nil, out, "", false, false).Encode(img)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
