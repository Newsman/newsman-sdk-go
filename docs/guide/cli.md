# The command line tool

The module has a command named `newsman`: every operation of the API from a terminal (the
window where commands are typed), a script or a scheduled job. Install it with Go:

```sh
go install github.com/Newsman/newsman-sdk-go/cmd/newsman@latest
newsman help
newsman help import
```

`go install` builds the command and puts it in the `bin` folder of your Go workspace
(`$(go env GOPATH)/bin`, usually `~/go/bin`); add that folder to your `PATH` if it is not there.
To run it once without installing it:

```sh
go run github.com/Newsman/newsman-sdk-go/cmd/newsman@latest help
```

`newsman help <command>` and `newsman <command> --help` show the help of one command, and
`newsman --version` shows the version.

## The token

The tool looks for the token in this order; the first one found wins:

1. `--token=<user id>-<api key>` (other users of the computer can see a command line; prefer
   the next ones)
2. `--profile=NAME`
3. the environment: `NEWSMAN_API_TOKEN`, or `NEWSMAN_USER_ID` with `NEWSMAN_API_KEY`
4. the profile named by `NEWSMAN_PROFILE`, or the default profile

"The environment" is the set of environment variables: named values the system hands to a
program when it starts. In a Unix shell, `export NEWSMAN_API_TOKEN=...` sets one for the
commands that follow.

A profile is a token saved on this computer under a name:

```sh
newsman login                      # asks for the token, checks it, saves the profile "default"
newsman login --profile=client-a   # a second account
newsman profiles
newsman logout --profile=client-a
newsman doctor                     # checks Go, where the token comes from, and the connection
```

- `login` shows nothing of the token while you type it. With `--token`, or with the token sent
  on the standard input (see "In scripts" below), it asks nothing. It saves the profile only
  after NewsMAN accepted the token.
- The first profile saved becomes the default one; `--make-default` makes a later one the
  default. `login --read-only` saves a profile whose commands never change anything.
- `profiles` lists the name, the user id, the mode and the endpoint of each profile. The API
  keys are never shown.
- `logout` removes the profile from this computer. The API key itself stays valid: delete it in
  the NewsMAN account (Account > API) to revoke it.

Profiles are kept in `~/.config/newsman/config.json`, in a file only you can read. The file is
elsewhere when one of these environment variables is set: `NEWSMAN_CONFIG` (the path of the
file) or `XDG_CONFIG_HOME` (then `newsman/config.json` under it). Where there is no `HOME`, the
tool uses `newsman/config.json` under `APPDATA`. The tools of the other NewsMAN SDKs (PHP,
Node.js, Python) read and write the same file, so a login made with one works in the others.

## Exploring the API

```sh
newsman list-methods                    # the 17 namespaces and their 218 operations
newsman list-methods subscriber
newsman list-methods --search=unsubscribe
newsman describe subscriber.saveSubscribe
```

Operations are named as the API names them (`subscriber.saveSubscribe`), not as the Go methods
are.

`list-methods` prints one line per operation: its name, its HTTP method, its effect (`read`,
`write`, `send` or `delete`) and a summary. `--read` keeps the operations that only read,
`--write` the ones that change something, `--names` prints the names alone, `--json` prints
JSON.

`describe` shows the parameters, the answer, the errors, the rate limit and an example command.
Where NewsMAN's reference is silent or wrong, it also prints notes on what the API was seen to
do. For example:

```sh
newsman describe list.all
```

```text
list.all   GET   read
Returns a hash array with all available lists

Parameters
  none

Answer
  array
  An array of lists. Each list has 3 entries: list_name, list_id and list_type (keys)
  Example: [{"list_id":"my_list_id","list_name":"My List Name","list_type":"newsletter"}]

Example
  newsman api list.all
```

These two commands need no token.

## Calling an operation

```sh
newsman api list.all
newsman api subscriber.getByEmail --list_id=12345 --email=john@example.org
newsman api subscriber.saveSubscribe --list_id=12345 --email=john@example.org --ip=203.0.113.10 \
    --props='{"city":"Cluj"}'
newsman api newsletter.create --data=@newsletter.json
```

| Form               | Meaning                                                             |
| ------------------ | ------------------------------------------------------------------- |
| `--name=value`     | One parameter, by its API name                                      |
| `--name:json=JSON` | The value as JSON, exactly: `--firstname:json=null`                 |
| `--name:file=PATH` | The content of a file as the value: `--html:file=newsletter.html`   |
| `-p name=value`    | The same as `--name=value`, for a name that clashes with an option  |
| `--data=JSON`      | All parameters as one JSON object; `--data=@file.json` reads a file |

- A value is read by the type of its parameter: `--list_id=12345` is sent as a number, and a
  parameter that takes a list or an object reads JSON, as `--props` above.
- Text stays text: `--lastname=null` sends the word "null". To send the value null write
  `--lastname:json=null`.
- A required parameter that may be null is sent as null when it is left out.
- `--name value` works like `--name=value`, and `--list-id` is the same as `--list_id`.
- A parameter the operation does not have is refused, with the names it does have.
- `--data=-` reads the JSON object from the standard input (explained below).
- `--force` calls an operation this version of the tool does not know.

A program has three channels: the standard input (what is typed or sent into it), the standard
output (its results) and the standard error (its messages). The answer is printed as JSON on
the standard output; notes and errors go to the standard error. So the output can be handed to
another command with a pipe (`|`):

```sh
newsman api subscriber.search --list_id=12345 --keywords=example.org --status=subscribed \
    --all --jsonl | jq -r .email
```

(`jq` is a separate program that reads JSON; here it prints the `email` of each line.)

| Option          | Meaning                                                    |
| --------------- | ---------------------------------------------------------- |
| `--all`         | Follow the pages of a paged operation and print every item |
| `--page-size=N` | Items asked per call, with `--all`                         |
| `--max-items=N` | Stop after N items, with `--all`                           |
| `--jsonl`       | Print a list one item per line                             |
| `--compact`     | Print JSON on one line                                     |
| `--csv`         | Ask for CSV, for the operations that offer it              |

With `--all` the tool sets the paging parameters itself. On an operation that is not paged it
is refused, with the list of the paged ones.

## Common jobs

```sh
newsman lists
newsman subscriber 12345 john@example.org
newsman subscribe 12345 john@example.org --firstname=John --prop city=Cluj
newsman unsubscribe 12345 john@example.org
newsman import 12345 subscribers.csv --segment=5 --wait
newsman send-status 12345 d28a6e4a-f0e7-11f1-b74a-f779be742060 john@example.org
```

`lists` shows the id, the type (newsletter or sms) and the name of each list. `subscriber`
looks an address up. Both print a table, or JSON with `--json`.

`subscribe` takes `--firstname`, `--lastname`, `--ip` and `--prop name=value` (may be
repeated). Without `--ip` it sends `0.0.0.0`, for "not known": NewsMAN refuses an empty value
and `127.0.0.1`. An address that unsubscribed before is subscribed again. With `--double-opt-in`
NewsMAN sends a confirmation email first and the person is subscribed after the click;
`--form-id=ID` names the NewsMAN form whose confirmation email is used.

`import` reads CSV with a header line (comma, semicolon or tab), JSON Lines (`.jsonl`,
`.ndjson`: one JSON object per line) or JSON (`.json`: a list of objects). The column `email`
is required; any column other than `firstname`, `lastname` and `ip` is saved as a property.
NewsMAN imports in the background: the command prints the import ids and ends. With `--wait` it
waits until NewsMAN finishes (`--wait-timeout` seconds at most, 600 by default) and prints the
result; `--segment=ID` (may be repeated) adds the subscribers to a segment and
`--delay=SECONDS` starts the import later.

`send-status` says what became of a transactional email for one recipient: `pending` (the
history has nothing yet), `sent`, `viewed`, `clicked`, `bounced` or `rejected`, with the reason
and the history entries. It takes the send id NewsMAN answered the send with; `--json` gives
the same for scripts. NewsMAN writes the history a moment after the send, so a status asked at
once is usually `pending`. Pass `--account-id=ID` when NewsMAN answers "Could not find the SMTP
account".

## Safety

- `--dry-run` (on `newsman api`) prints the request and sends nothing. It needs no token.
- An operation that sends messages or deletes asks first: type `yes` to go on. In a script
  nobody can answer, so it is refused unless `--yes` is given. `unsubscribe` and
  `subscribe --double-opt-in` ask too.
- `--read-only`, or `NEWSMAN_READ_ONLY=1` in the environment, or a profile saved with
  `login --read-only`, refuses every operation that changes something. Use it for jobs and
  agents that should only look.

What a dry run prints:

```sh
newsman api subscriber.saveSubscribe --list_id=12345 --email=john@example.org --ip=203.0.113.10 \
    --props='{"city":"Cluj"}' --dry-run
```

```json
{
    "dry_run": true,
    "operation": "subscriber.saveSubscribe",
    "effect": "write",
    "http_method": "POST",
    "url": "https://api.newsman.app/v2/subscriber/saveSubscribe",
    "body": {
        "list_id": 12345,
        "email": "john@example.org",
        "firstname": null,
        "lastname": null,
        "ip": "203.0.113.10",
        "props": {
            "city": "Cluj"
        }
    }
}
```

## In scripts

`--json` prints results and errors as JSON; `--quiet` (or `-q`) prints no notes. The exit code
says what happened. An exit code is the number every command hands back when it ends: 0 means
it worked. In a shell, `$?` holds the exit code of the last command.

| Code | Meaning                  | Code | Meaning                              |
| ---- | ------------------------ | ---- | ------------------------------------ |
| 0    | Done                     | 4    | NewsMAN answered with an error       |
| 1    | Unexpected failure       | 5    | A rate limit was reached             |
| 2    | Wrong command line       | 6    | NewsMAN could not be reached         |
| 3    | Token missing or refused | 7    | Refused: read-only, or not confirmed |

```sh
newsman import 12345 export.csv --wait --quiet
code=$?
if [ "$code" -ne 0 ]; then
    echo "The NewsMAN import failed with code $code" >&2
fi
```

- Code 3 also covers a key that may not call the operation, and code 6 an answer of NewsMAN
  that could not be read or an HTTP status of 500 and above.
- `import --wait` ends with code 4 when not every import finished.
- `send-status` ends with code 0 whatever the state is: read the state from the output.

With `--json` an error is one line of JSON on the standard error:

```json
{"error":{"type":"configuration","message":"No NewsMAN token is configured. ...","exit_code":3}}
```

When NewsMAN answered with an error, the object also has `code` (NewsMAN's error code) and
`operation`.

In a job, give the token in the environment, or save a profile once by sending the token on the
standard input:

```sh
printf '%s' "$NEWSMAN_API_TOKEN" | newsman login --profile=jobs
```

Options every command takes:

| Option              | Meaning                                                  |
| ------------------- | -------------------------------------------------------- |
| `--token=TOKEN`     | The token                                                |
| `--profile=NAME`    | Use a saved profile                                      |
| `--endpoint=URL`    | The API base URL (default `https://api.newsman.app/v2/`) |
| `--timeout=SECONDS` | Give up on a call after this long (default 30)           |
| `--no-retry`        | Do not repeat a call that failed                         |
| `--read-only`       | Refuse every operation that changes something            |
| `--json`            | Print results and errors as JSON                         |
| `--compact`         | Print JSON on one line                                   |
| `--quiet`, `-q`     | Print no notes, only results and errors                  |

The environment variables it reads: `NEWSMAN_API_TOKEN`, `NEWSMAN_USER_ID` with
`NEWSMAN_API_KEY`, `NEWSMAN_PROFILE`, `NEWSMAN_API_ENDPOINT`, `NEWSMAN_READ_ONLY` and
`NEWSMAN_CONFIG`.

## The same tool as the other SDKs

The commands, the options, the exit codes and the profile file are the same as in the tools of
the NewsMAN SDKs for PHP, Node.js, Python and Ruby: what you know of one holds for the others.

Next: [AI agents](ai-agents.md)
