//go:build pprof

package main

import (
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime"
)

// In a build with the pprof tag, OAS_PPROF names an address to serve net/http/pprof on, for profiling under load, with
// lock contention and blocking sampled too. Release builds leave it out.
func init() {
	if addr := os.Getenv("OAS_PPROF"); addr != "" {
		runtime.SetMutexProfileFraction(20)
		runtime.SetBlockProfileRate(100_000)
		go func() { log.Println(http.ListenAndServe(addr, nil)) }()
	}
}
