// Command newsman is the NewsMAN command line tool: explore the API, call any operation, look up
// and subscribe people, import subscribers, check what became of a transactional email, and run
// as an MCP server for AI agents.
//
//	go install github.com/Newsman/newsman-sdk-go/cmd/newsman@latest
//	newsman help
package main

import (
	"os"

	"github.com/Newsman/newsman-sdk-go/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
