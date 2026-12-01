// anafarg-yaml enforces two-space block YAML while retaining comments and anchors.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

func main() {
	write := flag.Bool("write", false, "format files in place")
	check := flag.Bool("check", false, "check formatting without changing files (default)")
	flag.Parse()
	if *write && *check {
		fmt.Fprintln(os.Stderr, "choose -check or -write")
		os.Exit(2)
	}
	roots := flag.Args()
	if len(roots) == 0 {
		roots = []string{"chart", "examples", "skaffold.yaml"}
	}
	failed, checked := false, 0
	seen := map[string]bool{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				// Helm templates contain Go expressions rather than plain YAML.
				if path == filepath.Join("chart", "templates") || entry.Name() == ".git" || entry.Name() == ".build" {
					return filepath.SkipDir
				}
				return nil
			}
			if seen[path] || (filepath.Ext(path) != ".yaml" && filepath.Ext(path) != ".yml") {
				return nil
			}
			seen[path] = true
			checked++
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			formatted, err := format(data)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if bytes.Equal(data, formatted) {
				return nil
			}
			if *write {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if err := os.WriteFile(path, formatted, info.Mode().Perm()); err != nil {
					return err
				}
				fmt.Println(path)
			} else {
				fmt.Fprintf(os.Stderr, "%s: use indented block YAML (run make fmt-yaml)\n", path)
				failed = true
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
	fmt.Printf("YAML style: %d files checked\n", checked)
}

func format(data []byte) ([]byte, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	for {
		var doc yaml.Node
		if err := decoder.Decode(&doc); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		var block func(*yaml.Node)
		block = func(node *yaml.Node) {
			if node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode {
				node.Style &^= yaml.FlowStyle
			}
			for _, child := range node.Content {
				block(child)
			}
		}
		block(&doc)
		if err := encoder.Encode(&doc); err != nil {
			return nil, err
		}
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(out.String(), "\n") + "\n"), nil
}
