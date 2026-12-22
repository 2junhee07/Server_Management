package main

import (
	"context"
	"encoding/json"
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
		go func() {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
		if err := agent.Stream(context.Background(), os.Stdout, agent.NewProcSource(""), 2*time.Second); err != nil {
			fmt.Fprintln(os.Stderr, "stream:", err)
			os.Exit(1)
		}
	case "inventory":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := json.NewEncoder(os.Stdout).Encode(agent.Collect(ctx, "", agent.RunExec)); err != nil {
			fmt.Fprintln(os.Stderr, "inventory:", err)
			os.Exit(1)
		}
	case "docker":
		if len(os.Args) != 4 {
			usage()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		c, err := agent.DockerAction(ctx, agent.RunExec, os.Args[2], os.Args[3])
		if err != nil {
			fmt.Fprintln(os.Stderr, "docker:", err)
			os.Exit(1)
		}
		json.NewEncoder(os.Stdout).Encode(c)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: server-hub-agent version|stream|inventory|docker <start|stop|restart|rm> <id>")
	os.Exit(2)
}
