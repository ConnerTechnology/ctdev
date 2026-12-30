package profile

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/component"
	"github.com/pelletier/go-toml/v2/unstable"
)

// EditComponents edits one direct list in a profile or assignment. An empty
// table selects the common components, otherwise use "nixos" or "macos".
// Nothing outside the selected array is rewritten. Changes to an array with
// embedded comments require manual editing to avoid discarding those comments.
func EditComponents(data []byte, table string, names []string, add bool) ([]byte, error) {
	if table != "" && table != "nixos" && table != "macos" {
		return nil, fmt.Errorf("invalid component table %q", table)
	}
	lists, err := parse(data, true)
	if err != nil {
		return nil, err
	}
	key := table
	if key == "" {
		key = "components"
	}
	current, exists := lists[key]
	requested := make(map[string]bool)
	for _, name := range names {
		if component.FindByName(name) == nil {
			return nil, fmt.Errorf("unknown component %q", name)
		}
		requested[name] = true
	}

	// Keep the author's order. Removing the last member leaves an explicit [].
	next := slices.Clone(current)
	if add {
		for _, name := range names {
			if !slices.Contains(next, name) {
				next = append(next, name)
			}
		}
	} else {
		next = slices.DeleteFunc(next, func(name string) bool { return requested[name] })
	}
	if slices.Equal(current, next) {
		return data, nil
	}
	// Normalize duplicates only in the list we're already changing.
	seen := make(map[string]bool)
	next = slices.DeleteFunc(next, func(name string) bool {
		duplicate := seen[name]
		seen[name] = true
		return duplicate
	})
	quoted := make([]string, len(next))
	for i, name := range next {
		quoted[i] = strconv.Quote(name)
	}
	array := "[" + strings.Join(quoted, ", ") + "]"
	updated, err := spliceArray(data, table, array, exists)
	if err != nil {
		return nil, err
	}
	// Check the semantic diff independently of the parser's source offsets.
	lists[key] = next
	got, err := parse(updated, true)
	if err != nil || !maps.EqualFunc(lists, got, slices.Equal[[]string]) {
		return nil, fmt.Errorf("cannot safely edit this TOML layout")
	}
	return updated, nil
}

// spliceArray uses the TOML parser's key/value ranges, so quoted keys, dotted
// keys, multiline arrays and trailing comments need no line-based heuristics.
func spliceArray(data []byte, table, array string, exists bool) ([]byte, error) {
	var p unstable.Parser
	p.Reset(data)
	section := ""
	for p.NextExpression() {
		n := p.Expression()
		if n.Kind == unstable.Table {
			section = string(n.Child().Data)
			continue
		}
		if n.Kind != unstable.KeyValue {
			continue
		}
		key := n.Key()
		key.Next()
		scope, field := section, string(key.Node().Data)
		if key.Next() {
			scope, field = field, string(key.Node().Data)
		}
		if n.Value().Kind == unstable.InlineTable && field == table {
			// parse has already checked this table contains only components.
			n = n.Value().Child()
		} else if scope != table || field != "components" {
			continue
		}
		raw := p.Raw(n.Raw)
		start := bytes.IndexByte(raw, '[')
		if start < 0 || bytes.Contains(raw, []byte("#")) {
			return nil, fmt.Errorf("edit the components array manually to preserve its comments")
		}
		return slices.Replace(bytes.Clone(data), int(n.Raw.Offset)+start, int(n.Raw.Offset)+len(raw), []byte(array)...), nil
	}
	if err := p.Error(); err != nil {
		return nil, err
	}
	if exists {
		return nil, fmt.Errorf("cannot locate components array")
	}
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	line := "components = " + array + newline
	if table == "" {
		// A root key must appear before all table headers.
		return append([]byte(line), data...), nil
	}
	line = "[" + table + "]" + newline + line
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = newline + line
	}
	return append(bytes.Clone(data), line...), nil
}
