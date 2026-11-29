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

	s, err := core.NewState(context.Background(), a)
	if err != nil {
		log.Fatal(err)
	}

	if err := tui.New(&s).Run(); err != nil {
		log.Fatal(err)
	}
}
