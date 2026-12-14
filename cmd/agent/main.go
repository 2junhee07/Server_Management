package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/2junhee07/Server_Management/internal/agent"
	"github.com/2junhee07/Server_Management/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "version":
		fmt.Println(version.Version)
	case "stream":
		ctx, cancel := context.WithCancel(context.Background())
		go func() { // hub closing the SSH session = stdin EOF
			io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
		if err := agent.Stream(ctx, os.Stdout, agent.NewProcSource(""), 2*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, "stream:", err)
			os.Exit(1)
		}
	// Task 3: add "inventory" and "docker" here.
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: server-hub-agent version|stream")
	os.Exit(2)
}
