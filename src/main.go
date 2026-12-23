// Command speedtest serves Speedtest for FygoOS: the FygoOS window (Unix
// socket) and the port from the package settings, both through
// gateway-fygoos, plus the automatic runs.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	gateway "github.com/ValentinDoche/gateway-fygoos"

	"speedtest-fygoos/speedtest"
)

func main() {
	socket := flag.String("socket", "app.sock", "Unix socket for the FygoOS gateway")
	prefix := flag.String("prefix", "/app/speedtest", "gateway path prefix")
	settings := flag.String("settings", "settings", "port settings (port_access=, port=)")
	data := flag.String("data", ".", "folder for config.json and results.jsonl")
	socketUIDs := flag.String("socket-uids", "", "UIDs allowed to make changes through the socket, besides root (e.g. 123,456)")
	flag.Parse()

	uids, err := speedtest.ParseUIDs(*socketUIDs)
	if err != nil {
		log.Fatalf("-socket-uids: %v", err)
	}
	access := speedtest.NewAccess(gateway.PeerUID, uids)

	if err := os.MkdirAll(*data, 0o755); err != nil {
		log.Fatal(err)
	}
	m, err := speedtest.New(speedtest.Options{DataDir: *data})
	if err != nil {
		log.Printf("loading data: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go m.Run(ctx)
	err = gateway.Serve(ctx, speedtest.Handler(m, *prefix, *settings, access), *socket, *settings)
	stop()
	m.Close()
	if err != nil {
		log.Fatal(err)
	}
}
