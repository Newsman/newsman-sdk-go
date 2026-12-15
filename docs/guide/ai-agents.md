# AI agents

There are four ways for an AI agent to work with NewsMAN through this module.

## 1. An agent that writes Go

[`AGENTS.md`](../../AGENTS.md) at the root of the repository is written for coding agents: how
to find an operation, how calls are shaped, the traps, the safety rules. Copy it, or the parts
you need, into your project's own agent notes. [`llms.txt`](../../llms.txt) is the index of the
documentation in the format agents expect.

Every generated method carries, in its doc comment, the API's description, the answer and the
error codes, and every field of a params struct the description of its parameter. So an agent
that reads the module's source, or runs `go doc`, needs no other reference. The
[reference pages](../reference/README.md) have the same, one page per namespace.

The same data can be read in code, from package `reference`:

```go
op, ok := reference.Describe("subscriber.saveSubscribe")
if ok {
	fmt.Println(op.Effect)         // write
	fmt.Println(op.GoName)         // Subscriber.SaveSubscribe
	fmt.Println(op.Params.Names()) // [list_id email firstname lastname ip props]
	fmt.Println(op.Notes)          // what the API was seen to do where NewsMAN's reference is silent
}

fmt.Println(newsman.OperationRisk("newsletter.confirm")) // send
```

`reference.Describe` gives false for an operation that does not exist.

## 2. An agent with a terminal

The [command line tool](cli.md) was built with agents in mind:

- `newsman list-methods`, `newsman list-methods --search=TEXT` and
  `newsman describe <operation>` answer "what can I call and how", without a token;
- results are JSON on the standard output, errors are JSON with `--json`, and the exit code
  (the number a command hands back when it ends) tells the kind of failure;
- `newsman api <operation> ... --dry-run` shows a request without sending it;
- an operation that sends messages or deletes is refused when no person is at the keyboard,
  unless the command carries `--yes`;
- `NEWSMAN_READ_ONLY=1` in the agent's environment (the named values a program is started
  with) makes every change impossible.

## 3. An MCP server

The [Model Context Protocol](https://modelcontextprotocol.io) (MCP) is the way an AI
application starts a helper program and calls the tools it offers. `newsman mcp` is such a
program. It talks on its standard input and output, the two channels a program has for what is
sent into it and for what it prints: the AI application (the "MCP client") starts the command
and writes to it. Nothing listens on the network.

Install the command (see [The command line tool](cli.md)), then give its full path to the MCP
client:

```json
{
    "mcpServers": {
        "newsman": {
            "command": "/home/me/go/bin/newsman",
            "args": ["mcp"],
            "env": { "NEWSMAN_API_TOKEN": "<user id>-<api key>" }
        }
    }
}
```

`go env GOPATH` says where the `bin` folder is. An MCP client starts the server with an almost
empty environment: a token exported in your shell is not seen. Give it in `"env"` as above, or
save a profile once with `newsman login` (then no token is needed in the configuration). Without
a token the server does not start: it ends with exit code 3 and says so on the standard error.

The server offers four tools instead of 218, so it does not fill the agent's context:

| Tool                         | What it does                                          |
| ---------------------------- | ----------------------------------------------------- |
| `newsman_list_operations`    | The operations, by namespace, search word or effect   |
| `newsman_describe_operation` | Parameters, answer, errors and notes of one operation |
| `newsman_read`               | Runs an operation that only reads                     |
| `newsman_write`              | Runs an operation that changes something              |

When it starts, the server also tells the agent how to work: list the operations, describe the
one it needs, then call it. The answer of `newsman_describe_operation` names the tool to call
the operation with (`call_with`) and says whether it needs a confirmation (`needs_confirm`).

### What the agent may do

- **By default the server is read-only**: `newsman_write` is not offered at all.
- `newsman mcp --allow-writes` adds `newsman_write`. An operation that sends messages or deletes
  still runs only when the agent passes `"confirm": true`, which gives the MCP client a moment
  to ask you. `"dry_run": true` checks the call and shows what would be sent, without sending
  it.
- `--read-only`, `NEWSMAN_READ_ONLY=1` or a profile saved as read-only keeps the server
  read-only even with `--allow-writes`.
- `--allow=PATTERN` (may be repeated) narrows what is offered: `--allow=subscriber.*`,
  `--allow=list.all`. The agent neither sees nor can call the other operations. A pattern that
  matches no operation is taken for a typing mistake: the server does not start (exit code 2).
- Long lists are cut to `max_items` (100 unless the agent asks for more, 1000 at most) and to
  about 60,000 characters, the size MCP clients take in one result. A cut list comes as
  `{"items", "returned", "in_answer", "note"}`, where `in_answer` is the number of items
  NewsMAN returned. For a paged operation `"all": true` follows the pages until `max_items`
  items are read; the answer is then `{"items", "returned", "more_available"}`.
- The parameters are checked before the call: one the operation does not have, or a required
  one that is missing, is refused with the names the operation takes. A required parameter that
  may be null is sent as null when it is left out.
- An error of NewsMAN is given to the agent as the result of the tool, with its message, its
  code and the operation.

Give an agent the smallest set that does its job, and a key of a test account while you try
things out: an email sent to a list cannot be taken back.

The same options on the command line:

```sh
newsman mcp
newsman mcp --allow-writes --allow='subscriber.*' --allow=list.all
```

### The server inside a program of your own

Package `mcp` is the server, for a program that wants to run it on its own streams. The tools
come from package `agent`; `agent.AllowWrites()` and `agent.Allow(patterns...)` are the two
settings above:

```go
package main

import (
	"context"
	"log"
	"os"

	newsman "github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/agent"
	"github.com/Newsman/newsman-sdk-go/mcp"
)

func main() {
	client, err := newsman.New(os.Getenv("NEWSMAN_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}
	tools, err := agent.New(client, agent.Allow("list.all", "subscriber.*"))
	if err != nil {
		log.Fatal(err)
	}
	// Serves until the input ends: one JSON message per line in, one per line out.
	if err := mcp.Serve(context.Background(), tools, os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
```

`mcp.NewServer(tools)` gives the server as a value, for a program that carries the messages
another way.

## 4. The same four tools, for an agent written in Go

When your own program runs the agent (it calls a model, and the model asks for tools), no MCP
server is needed. Package `agent` gives the four tools as plain Go: their definitions for the
model, and one method that runs what the model asked for.

```go
tools, err := agent.New(client) // read-only; agent.AllowWrites() adds newsman_write
if err != nil {
	return err
}

definitions := tools.Definitions()   // for the model: name, description, input_schema of each tool
instructions := tools.Instructions() // for the system prompt: how to work with them

// When the model asks for a tool, run it and hand the result back as text:
runTool := func(name string, input json.RawMessage) (string, error) {
	answer, err := tools.Call(ctx, name, input)
	var refused *agent.ToolError
	if errors.As(err, &refused) {
		return "Error: " + refused.Message, nil // the model reads it and corrects its call
	}
	if err != nil {
		return "", err // the context ended, or the rate limiter failed
	}
	text, err := json.Marshal(answer)
	return string(text), err
}

text, err := runTool(agent.ToolRead, json.RawMessage(`{"operation": "list.all"}`))
```

- `Definitions()` gives `[]agent.Definition` with `Name`, `Description` and `InputSchema`;
  as JSON the keys are `name`, `description` and `input_schema`. Give them to the model in the
  shape its API wants; some want the schema under another key.
- `Call(ctx, name, arguments)` takes the name of the tool and the arguments as the model sent
  them (JSON text, or a `map[string]any`). It checks them the way the MCP server does, with
  the same limits and the same answers.
- An `*agent.ToolError` is a refusal the model can act on: an unknown operation, a wrong
  parameter, a send or a delete without `confirm`. Nothing was sent.
- An error NewsMAN answers with is not returned as an error: it is the result of the tool, an
  `agent.Failure` written as `{"error", "code", "operation"}`, for the model to read.
- `agent.New(client, agent.AllowWrites(), agent.Allow("subscriber.*"))` takes the two settings
  of the server.
- The tools are also methods, for code that calls them itself: `ListOperations`,
  `DescribeOperation`, `Read` and `Write`.

Next: [Testing your code](testing.md)
