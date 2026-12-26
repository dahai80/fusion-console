package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/dahai80/fusion-console/internal/config"
	"github.com/dahai80/fusion-console/internal/server"
)

var businessOwnershipCLINow = func() time.Time { return time.Now().UTC() }

func setBusinessOwnershipCLIClockForTest(now func() time.Time) func() {
	previous := businessOwnershipCLINow
	businessOwnershipCLINow = now
	return func() { businessOwnershipCLINow = previous }
}

func runBusinessOwnerCommand(args []string, output io.Writer) int {
	commands := map[string]bool{"claim": true, "renew": true, "revoke": true, "status": true}
	if len(args) == 0 || !commands[args[0]] {
		_, _ = fmt.Fprintln(output, "usage: console business-owner claim|renew|revoke|status [flags]")
		return 2
	}
	flags := flag.NewFlagSet("business-owner "+args[0], flag.ContinueOnError)
	flags.SetOutput(output)
	dataDir := flags.String("data-dir", config.DefaultDir(), "Console data directory")
	resourceType := flags.String("resource-type", "", "Resource type, for example freelancer_account")
	resourceKey := flags.String("resource-key", "", "Account/resource identifier")
	owner := flags.String("owner", "", "Operator identity responsible for this mutation")
	epoch := flags.Uint64("epoch", 0, "Explicit monotonic ownership epoch")
	ttl := flags.Duration("ttl", 7*24*time.Hour, "Lease lifetime from current UTC time")
	activate := flags.Bool("activate", false, "Explicitly activate external execution ownership")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *resourceType == "" || *resourceKey == "" {
		_, _ = fmt.Fprintln(output, "invalid business-owner arguments")
		return 2
	}
	if args[0] != "status" && (*owner == "" || *epoch == 0) {
		_, _ = fmt.Fprintln(output, "owner and a positive epoch are required")
		return 2
	}
	if args[0] == "claim" && !*activate {
		_, _ = fmt.Fprintln(output, "claim requires --activate; no ownership was changed")
		return 2
	}
	lease, err := server.ManageBusinessOwnership(*dataDir, args[0], server.BusinessOwnershipClaim{ResourceType: *resourceType, ResourceKey: *resourceKey, Owner: *owner, Epoch: *epoch, TTL: *ttl}, businessOwnershipCLINow)
	if err != nil {
		_, _ = fmt.Fprintf(output, "%v\n", err)
		return 1
	}
	encoder := json.NewEncoder(output)
	if err := encoder.Encode(lease); err != nil {
		_, _ = fmt.Fprintf(output, "ownership output failed: %v\n", err)
		return 1
	}
	return 0
}
