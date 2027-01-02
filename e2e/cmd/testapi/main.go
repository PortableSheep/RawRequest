// Command testapi serves the end-to-end test API on a fixed address, for
// tests that drive the desktop app from outside (see uitest/).
package main

import (
	"flag"
	"log"
	"net/http"

	"rawrequest/e2e/testapi"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:34116", "address to listen on")
	flag.Parse()
	log.Printf("test API on http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, testapi.Handler()))
}
