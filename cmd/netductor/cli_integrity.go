package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/PavelNeyman/netductor/internal/integrity"
)

func runIntegrity(args []string) {
	if len(args) < 1 {
		fmt.Print(`netductor integrity status [--json]
netductor integrity accept          # full rewrite file+SSH hash manifest (no UFW/stack)
netductor integrity accept-paths <path>...  # update only listed file hashes
`)
		return
	}
	switch args[0] {
	case "status", "check":
		d := integrity.Check()
		if len(args) > 1 && args[1] == "--json" {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(d)
			if !d.OK {
				os.Exit(1)
			}
			return
		}
		fmt.Printf("have_manifest=%v ok=%v\n", d.HaveManifest, d.OK)
		for _, f := range d.ChangedFiles {
			fmt.Println("changed:", f)
		}
		for _, s := range d.NewSSH {
			fmt.Println("new_ssh:", s)
		}
		for _, s := range d.MissingSSH {
			fmt.Println("missing_ssh:", s)
		}
		for _, n := range d.Notes {
			fmt.Println("note:", n)
		}
		if d.HaveManifest && !d.OK {
			os.Exit(1)
		}
	case "accept", "write", "snapshot":
		// Full snapshot (all DefaultPaths + SSH). Exit 0 if write succeeds even if
		// a concurrent change makes immediate Check() race non-OK.
		if err := integrity.WriteManifest(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		d := integrity.Check()
		fmt.Printf("integrity manifest written have=%v check_ok=%v\n", d.HaveManifest, d.OK)
		for _, f := range d.ChangedFiles {
			fmt.Println("changed:", f)
		}
	case "accept-paths", "update-paths":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: netductor integrity accept-paths <path>...")
			os.Exit(2)
		}
		if err := integrity.UpdateFileHashes(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("integrity paths updated:", strings.Join(args[1:], " "))
	default:
		fmt.Fprintln(os.Stderr, "unknown integrity subcommand")
		os.Exit(2)
	}
}
