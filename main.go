package main

import (
	"log"
	"os"

	"github.com/otknoy/flash/internal/flash"
)

func main() {
	if err := flash.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
