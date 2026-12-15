package main

import (
	"log"
	"os"
	"strconv"
	"strings"
)

func enabled() bool {
	raw := strings.TrimSpace(os.Getenv("GROWTH_RECURRENCE_WORKER_ENABLED"))
	if raw == "" {
		return false
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		log.Fatal("GROWTH_RECURRENCE_WORKER_ENABLED must be true or false")
	}
	return value
}

func main() {
	if !enabled() {
		log.Print("growth recurrence worker is disabled; no schedules will be claimed")
		return
	}
	// The fulfillment-context source is deliberately an injected application
	// port in internal/growthworker. The product owner must select and approve
	// that source in #869 before an executable adapter can be configured.
	log.Fatal("growth recurrence activation is fail-closed: no approved fulfillment-context source is configured (#869)")
}
