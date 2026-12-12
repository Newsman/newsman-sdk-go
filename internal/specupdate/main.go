// Command specupdate compares the live NewsMAN OpenAPI spec with the snapshot in
// resources/openapi/.
//
//	go run ./internal/specupdate           reports the differences, exits 1 when there are any
//	go run ./internal/specupdate -write    also replaces the snapshot; run go generate after
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

const specURL = "https://api.newsman.app/docs/spec/en"
const snapshotPath = "resources/openapi/newsman-v2.en.json"

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}

// stable is a value as JSON text with its object keys sorted, so two values compare as text.
func stable(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func get(m any, keys ...string) any {
	for _, k := range keys {
		mm, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = mm[k]
	}
	return m
}

// operationsOf is operation id => aspect => what matters to the SDK.
func operationsOf(spec map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	paths, _ := spec["paths"].(map[string]any)
	for _, item := range paths {
		ops, _ := item.(map[string]any)
		for _, raw := range ops {
			op, ok := raw.(map[string]any)
			if !ok || op["operationId"] == nil {
				continue
			}
			params := map[string]any{}
			list, _ := op["parameters"].([]any)
			for _, p := range list {
				pm, _ := p.(map[string]any)
				schema := pm["schema"]
				if schema == nil {
					schema = get(pm, "content", "application/json", "schema")
				}
				params[fmt.Sprint(pm["name"])] = map[string]any{"required": pm["required"] == true, "schema": schema}
			}
			body, _ := get(op, "requestBody", "content", "application/json", "schema").(map[string]any)
			required := map[string]bool{}
			reqList, _ := body["required"].([]any)
			for _, r := range reqList {
				required[fmt.Sprint(r)] = true
			}
			props, _ := body["properties"].(map[string]any)
			for name, sub := range props {
				rest := map[string]any{}
				if sm, ok := sub.(map[string]any); ok {
					for k, v := range sm {
						if k != "description" {
							rest[k] = v
						}
					}
				}
				params[name] = map[string]any{"required": required[name], "schema": rest}
			}
			var errs []string
			errList, _ := op["x-newsman-errors"].([]any)
			for _, e := range errList {
				em, _ := e.(map[string]any)
				errs = append(errs, fmt.Sprintf("%v %v", em["code"], em["message"]))
			}
			sort.Strings(errs)
			out[fmt.Sprint(op["operationId"])] = map[string]any{
				"http":       op["x-newsman-accepted-http"],
				"params":     params,
				"response":   get(op, "responses", "200", "content", "application/json", "schema"),
				"errors":     errs,
				"rate":       op["x-newsman-rate-limit"],
				"formats":    op["x-newsman-output-formats"],
				"deprecated": op["deprecated"] == true,
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func main() {
	write := flag.Bool("write", false, "replace the snapshot with the live spec")
	flag.Parse()

	req, _ := http.NewRequest("GET", specURL, nil)
	req.Header.Set("User-Agent", "newsman-sdk-go spec check")
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		fail("The live spec could not be downloaded (%v).", err)
	}
	live, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		fail("The live spec could not be downloaded (HTTP %d, %v).", resp.StatusCode, err)
	}
	snapshot, err := os.ReadFile(snapshotPath)
	if err != nil {
		fail("The snapshot could not be read: %v", err)
	}
	var liveSpec, snapshotSpec map[string]any
	if json.Unmarshal(live, &liveSpec) != nil || json.Unmarshal(snapshot, &snapshotSpec) != nil {
		fail("The live spec or the snapshot is not a readable OpenAPI document.")
	}
	if _, ok := liveSpec["paths"].(map[string]any); !ok {
		fail("The live spec or the snapshot is not a readable OpenAPI document.")
	}

	before, after := operationsOf(snapshotSpec), operationsOf(liveSpec)
	differences := 0
	for _, id := range sortedKeys(after) {
		if _, ok := before[id]; !ok {
			fmt.Println("ADDED    " + id)
			differences++
		}
	}
	for _, id := range sortedKeys(before) {
		if _, ok := after[id]; !ok {
			fmt.Println("REMOVED  " + id)
			differences++
		}
	}
	for _, id := range sortedKeys(after) {
		was, ok := before[id]
		if !ok {
			continue
		}
		now := after[id]
		for _, aspect := range sortedKeys(now) {
			if stable(now[aspect]) == stable(was[aspect]) {
				continue
			}
			if aspect == "params" {
				np, wp := now["params"].(map[string]any), was["params"].(map[string]any)
				var detail strings.Builder
				for _, name := range sortedKeys(np) {
					if _, ok := wp[name]; !ok {
						detail.WriteString(" +" + name)
					}
				}
				for _, name := range sortedKeys(wp) {
					if _, ok := np[name]; !ok {
						detail.WriteString(" -" + name)
					}
				}
				d := detail.String()
				if d == "" {
					d = " (types or required flags)"
				}
				fmt.Printf("CHANGED  %s params%s\n", id, d)
			} else {
				fmt.Printf("CHANGED  %s %s\n", id, aspect)
			}
			differences++
		}
	}

	textOnly := differences == 0 && string(live) != string(snapshot)
	if textOnly {
		fmt.Println("Only texts or examples changed (descriptions, code samples).")
	}
	if differences == 0 && !textOnly {
		fmt.Println("The live spec and the snapshot are identical.")
		return
	}
	if *write {
		if err := os.WriteFile(snapshotPath, live, 0o644); err != nil {
			fail("%v", err)
		}
		fmt.Println(`Snapshot replaced. Run "go generate ./...", then review the diff.`)
		return
	}
	fmt.Printf("%d difference(s). Run \"go run ./internal/specupdate -write\" and \"go generate ./...\" to take them in.\n", differences)
	os.Exit(1)
}
