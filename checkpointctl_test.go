// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestShadowsBuiltin(t *testing.T) {
	root := &cobra.Command{Use: "checkpointctl"}
	root.AddCommand(&cobra.Command{Use: "show", Run: func(*cobra.Command, []string) {}})
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	builtins := getBuiltinCommandNames(root)

	for _, name := range []string{"show", "help", "completion", "__complete", "__completeNoDesc"} {
		if !shadowsBuiltin(builtins, name) {
			t.Errorf("a plugin named %q would replace the built-in command", name)
		}
	}
	if shadowsBuiltin(builtins, "export") {
		t.Errorf("a plugin named %q should be registered", "export")
	}
}
