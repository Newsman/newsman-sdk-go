package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The tests that run the program itself start this test binary again, which then runs Main on
// its real streams in place of the tests.
func TestMain(m *testing.M) {
	if os.Getenv("NEWSMAN_CLI_TEST_MAIN") == "1" {
		var args []string
		if err := json.Unmarshal([]byte(os.Getenv("NEWSMAN_CLI_TEST_ARGS")), &args); err != nil {
			os.Exit(99)
		}
		os.Exit(Main(args))
	}
	os.Exit(m.Run())
}

type mainRun struct {
	code int
	out  string
	err  string
}

// mainCommand is the program run with these arguments, in its own small environment: no token,
// and no profile file of the person running the tests.
func mainCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	encoded, _ := json.Marshal(args)
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"NEWSMAN_CONFIG=" + filepath.Join(t.TempDir(), "config.json"),
		"NEWSMAN_CLI_TEST_MAIN=1",
		"NEWSMAN_CLI_TEST_ARGS=" + string(encoded),
	}
	if root := os.Getenv("SYSTEMROOT"); root != "" {
		cmd.Env = append(cmd.Env, "SYSTEMROOT="+root)
	}
	return cmd
}

func runMain(t *testing.T, args ...string) mainRun {
	t.Helper()
	cmd := mainCommand(t, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return mainRun{code: code, out: out.String(), err: errOut.String()}
}
