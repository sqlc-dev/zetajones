package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sqlc-dev/zetajones/internal/refparse"
	"github.com/sqlc-dev/zetajones/internal/testfile"
)

// runRegolden re-runs the reference parser over the statements already in
// the generated files of the selected pages, without fetching the docs. It
// refreshes the golden trees after a reference release bump when the docs
// cannot be downloaded. A statement whose outcome changed (an accepted case
// now rejected, or a Spanner-only statement now accepted) is reported, since
// only a full regeneration can reclassify it.
func runRegolden(bin, outDir string, pages []page) {
	parse := func(sql, mode string) result {
		tree, err := refparse.Parse(bin, sql+"\n", refparse.Options{LanguageFeatures: features, Mode: mode})
		return result{tree, err}
	}
	changed := 0
	for _, p := range pages {
		base := filepath.Join(outDir, p.out())
		cases, err := readTests(base + ".test")
		if err != nil {
			fatalf("%v", err)
		}
		results := make([]result, len(cases))
		parallel(len(cases), func(i int) { results[i] = parse(cases[i].sql, cases[i].mode) })
		var kept []testCase
		for i, c := range cases {
			if results[i].err != nil {
				fmt.Fprintf(os.Stderr, "%s: reference now rejects %q: %v\n", p.path, firstLine(c.sql), results[i].err)
				changed++
				continue
			}
			if c.tree != results[i].tree {
				changed++
			}
			c.tree = results[i].tree
			kept = append(kept, c)
		}
		rejects, err := readRejects(base + ".spanner.sql")
		if err != nil {
			fatalf("%v", err)
		}
		rres := make([]result, len(rejects))
		parallel(len(rejects), func(i int) { rres[i] = parse(rejects[i].sql, "") })
		var still []rejection
		for i, r := range rejects {
			if rres[i].err == nil {
				fmt.Fprintf(os.Stderr, "%s: reference now accepts Spanner-only statement %s; moved to the golden cases (drop its triage.txt entry)\n", p.path, r.id)
				kept = append(kept, testCase{section: r.section, sql: r.sql, tree: rres[i].tree})
				changed++
				continue
			}
			r.err = firstLine(rres[i].err.Error())
			still = append(still, r)
		}
		if err := writeTests(base+".test", p, kept); err != nil {
			fatalf("%v", err)
		}
		if err := writeRejects(base+".spanner.sql", p, still, spannerHeader); err != nil {
			fatalf("%v", err)
		}
	}
	fmt.Printf("%d statements changed\n", changed)
}

// readTests reads back the cases writeTests wrote. Missing files have no
// cases.
func readTests(path string) ([]testCase, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parsed := testfile.Parse(string(data))
	chunks := strings.Split(string(data), "\n==\n")
	if len(chunks) != len(parsed) {
		return nil, fmt.Errorf("%s: %d chunks but %d cases", path, len(chunks), len(parsed))
	}
	var out []testCase
	for i, c := range parsed {
		var section string
		for line := range strings.SplitSeq(chunks[i], "\n") {
			if _, frag, ok := strings.Cut(line, "#"); ok && strings.HasPrefix(line, "# https://") {
				_, section, _ = strings.Cut(frag, "#")
			}
		}
		tc := testCase{section: section, sql: strings.TrimSuffix(c.SQL, "\n"), tree: c.Expected}
		for _, o := range c.Options {
			if m, ok := strings.CutPrefix(o, "mode="); ok {
				tc.mode = m
			}
		}
		out = append(out, tc)
	}
	return out, nil
}

// readRejects reads back the statements writeRejects wrote: per statement a
// "# <url>#<section>" line, a "# id <id>[: note]" line, a "# <error>" line,
// then the SQL followed by ";".
func readRejects(path string) ([]rejection, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []rejection
	blocks := strings.Split(string(data), "\n# https://")
	for _, block := range blocks[1:] {
		lines := strings.SplitN(block, "\n", 4)
		if len(lines) < 4 || !strings.HasPrefix(lines[1], "# id ") {
			return nil, fmt.Errorf("%s: malformed block:\n%s", path, block)
		}
		_, section, _ := strings.Cut(lines[0], "#")
		id, note, _ := strings.Cut(strings.TrimPrefix(lines[1], "# id "), ": ")
		sql := strings.TrimSuffix(strings.TrimRight(lines[3], "\n"), ";")
		if stmtID(sql) != id {
			return nil, fmt.Errorf("%s: id %s does not match its SQL", path, id)
		}
		out = append(out, rejection{section: section, sql: sql, id: id, note: note})
	}
	return out, nil
}
