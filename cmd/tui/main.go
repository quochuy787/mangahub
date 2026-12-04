// Command tui is the MangaHub terminal client.
package main

import (
	"log"
	"os"

	"mangahub/internal/tui"
)

func main() {
	url := os.Getenv("API_URL")
	if url == "" {
		url = "http://127.0.0.1:8080"
	}
	if err := tui.Run(url); err != nil {
		log.Fatal(err)
	}
}
