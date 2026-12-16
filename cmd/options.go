package cmd

import (
	"fmt"

	"github.com/checkpoint-restore/checkpointctl/internal"
)

var (
	format             *string = &internal.Format
	stats              *bool   = &internal.Stats
	mounts             *bool   = &internal.Mounts
	outputFilePath     *string = &internal.OutputFilePath
	pID                *uint32 = &internal.PID
	psTree             *bool   = &internal.PsTree
	psTreeCmd          *bool   = &internal.PsTreeCmd
	psTreeEnv          *bool   = &internal.PsTreeEnv
	files              *bool   = &internal.Files
	sockets            *bool   = &internal.Sockets
	showUnchanged      *bool   = &internal.ShowUnchanged
	showAll            *bool   = &internal.ShowAll
	searchPattern      *string = &internal.SearchPattern
	searchRegexPattern *string = &internal.SearchRegexPattern
	searchContext      *int    = &internal.SearchContext
	showMetdata        *bool   = &internal.Metadata
	pageSizeFlag       *int    = &internal.PageSize
)

// validatePageSize checks --page-size. Zero means the page size is taken
// from the checkpoint.
func validatePageSize() error {
	if *pageSizeFlag != 0 && (*pageSizeFlag < 0 || !internal.ValidPageSize(uint64(*pageSizeFlag))) {
		return fmt.Errorf("--page-size must be a power of 2 between %d and %d, got %d",
			internal.MinPageSize, internal.MaxPageSize, *pageSizeFlag)
	}
	return nil
}

func validateFormat() error {
	switch *format {
	case "tree", "json":
		return nil
	default:
		return fmt.Errorf("invalid output format: %s", *format)
	}
}
