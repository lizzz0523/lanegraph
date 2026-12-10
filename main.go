package main

import (
	"context"
	"log"
	"os"

	"github.com/lizzz0523/lanegraph/internal/core"
	"github.com/lizzz0523/lanegraph/internal/tui"
)

func main() {
	a, err := core.ParseArgs(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}

	state, err := core.NewState(context.Background(), a.Path)
	if err != nil {
		log.Fatal(err)
	}

	session := core.NewSession(a.Debug)
	if a.HeadOnly {
		session.SelectHead(state.Refs)
	}

	if err := tui.New(&state, &session).Run(); err != nil {
		log.Fatal(err)
	}
}
