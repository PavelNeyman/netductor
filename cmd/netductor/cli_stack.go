package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/PavelNeyman/netductor/internal/stack"
)

func runStack(args []string) {
	o := parseCLIOpts(args)
	if len(o.Rest) == 0 || o.Help || (len(o.Rest) > 0 && (o.Rest[0] == "help")) {
		fmt.Print(`netductor stack — release apply on this node (CF-18.3)

  netductor stack status [--json]
  netductor stack preflight [vX.Y.Z]
  netductor stack prepare [vX.Y.Z] [--wait]   # Phase A: stage+SHA, queue prepare on egress
  netductor stack prepare-status [vX.Y.Z] [--json]
  netductor stack commit [vX.Y.Z] [--control-only] [--no-backup]  # Phase B: install from stage
  netductor stack apply-fleet [vX.Y.Z] [--no-backup]  # prepare --wait + commit
  netductor stack apply [vX.Y.Z] [--dry-run] [--chain] [--control-only] [--no-backup]
    default: fleet (prepare+commit) when secondaries registered; --control-only = primary only
  netductor stack schedule [vX.Y.Z]
  netductor stack rollback | heal | promote
  netductor stack pin [reason] | unpin
  netductor stack watchdog | watchdog-install
`)
		return
	}
	args = o.Rest
	switch args[0] {
	case "status":
		st := stack.Collect()
		if o.JSON || true { // status is always structured; --json kept for canon
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st)
		}
	case "preflight":
		tag := ""
		if len(args) > 1 {
			tag = args[1]
		}
		pf := stack.Preflight(tag)
		fmt.Print(stack.FormatPreflight(pf))
		if !pf.OK {
			os.Exit(1)
		}
		return
	case "prepare":
		tag := ""
		wait := false
		for _, a := range args[1:] {
			if a == "--wait" {
				wait = true
				continue
			}
			if !strings.HasPrefix(a, "-") && tag == "" {
				tag = a
			}
		}
		if tag == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor stack prepare vX.Y.Z [--wait]")
			os.Exit(2)
		}
		rep, err := stack.PrepareFleetStrict(tag)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if wait {
			wrep, werr := stack.WaitPrepareEgress(tag, 15*time.Minute)
			_ = enc.Encode(wrep)
			if werr != nil {
				fmt.Fprintln(os.Stderr, werr)
				os.Exit(1)
			}
		}
		return
	case "prepare-status":
		tag := ""
		if len(args) > 1 {
			tag = args[1]
		}
		rep := stack.CollectPrepareStatus(tag)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		if !rep.OK {
			os.Exit(1)
		}
		return
	case "commit":
		tag := ""
		controlOnly := false
		noBackup := false
		for _, a := range args[1:] {
			switch a {
			case "--control-only":
				controlOnly = true
			case "--no-backup":
				noBackup = true
			default:
				if !strings.HasPrefix(a, "-") && tag == "" {
					tag = a
				}
			}
		}
		if tag == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor stack commit vX.Y.Z [--control-only] [--no-backup]")
			os.Exit(2)
		}
		err := stack.CommitFromStage(tag, stack.CommitOpts{NoBackup: noBackup, SkipSecondaries: controlOnly})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		installBashCompletionBestEffort()
		return
	case "apply-fleet":
		tag := ""
		noBackup := false
		for _, a := range args[1:] {
			if a == "--no-backup" {
				noBackup = true
				continue
			}
			if !strings.HasPrefix(a, "-") && tag == "" {
				tag = a
			}
		}
		if tag == "" {
			fmt.Fprintln(os.Stderr, "usage: netductor stack apply-fleet vX.Y.Z [--no-backup]")
			os.Exit(2)
		}
		if err := stack.ApplyFleet(tag, noBackup); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		installBashCompletionBestEffort()
		return
	case "apply":
		tag := ""
		controlOnly := false
		noBackup := false
		for _, a := range args[1:] {
			switch a {
			case "--control-only":
				controlOnly = true
			case "--no-backup":
				noBackup = true
			case "--chain", "--dry-run", "--json", "--help", "-h":
				// handled via parseCLIOpts / o.*
			default:
				if !strings.HasPrefix(a, "-") && tag == "" {
					tag = a
				}
			}
		}
		if o.DryRun {
			pf := stack.Preflight(tag)
			fmt.Print(stack.FormatPreflight(pf))
			if o.Chain {
				if steps, err := stack.ResolveApplyPath(tag); err == nil {
					fmt.Println("chain:", stack.FormatApplyPath(steps))
				}
			}
			mode := "fleet"
			if controlOnly {
				mode = "control-only"
			}
			fmt.Println("dry-run: stack apply not executed (" + mode + ")")
			if !pf.OK {
				os.Exit(1)
			}
			return
		}
		var err error
		if o.Chain {
			err = stack.ApplyChain(tag)
		} else if controlOnly {
			err = stack.ApplyOpts(tag, noBackup)
		} else {
			// Phase C: default fleet when any secondary registered; else primary apply.
			err = stack.ApplyDefault(tag, noBackup)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		installBashCompletionBestEffort()
	case "rollback":
		if err := stack.Rollback(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "heal":
		if err := stack.HealVersion(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		st := stack.Collect()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
	case "watchdog":
		stack.WatchdogOnce()
		st := stack.Collect()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
	case "promote":
		if !stack.PromoteLastGood() {
			fmt.Println("promote: nothing to do (or refused dirty prev/pin)")
			return
		}
		fmt.Println("promoted")
		return
	case "schedule":
		tag := ""
		if len(args) > 1 {
			tag = args[1]
		}
		if err := stack.ScheduleApply(tag); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("scheduled", tag)
		return
	case "pin":
		reason := "manual"
		if len(args) > 1 {
			reason = strings.Join(args[1:], " ")
		}
		if err := stack.Pin(reason); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("stack pinned")
		return
	case "unpin":
		_ = stack.Unpin()
		fmt.Println("stack unpinned")
		return
	case "watchdog-install":
		if err := stack.InstallWatchdogTimer(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("stack watchdog timer enabled")
	default:
		fmt.Fprintln(os.Stderr, "unknown stack subcommand:", args[0])
		os.Exit(2)
	}
}
