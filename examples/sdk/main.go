// An offline SDK consumer. Run from this directory with GOWORK=off.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	agent "github.com/AraceaeDai/e-agent/go/sdk"
)

func main() {
	root, err := os.MkdirTemp("", "eagent-example-*")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(root)
	a := agent.NewAt(root)
	a.OnEvent = func(e agent.Event) { fmt.Println(e.Sequence, e.Kind) }
	// Omit this replacement to use the configured online model.
	a.Model = func(_ context.Context, q agent.Request) (agent.Message, error) {
		return agent.Message{Role: "assistant", Text: "Received: " + q.Messages[len(q.Messages)-1].Text}, nil
	}
	result, err := a.Run(context.Background(), "hello")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Status, result.Text)
}
