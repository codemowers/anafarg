// anafarg-schema synchronizes CRD structure and browser choices with Go types.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/presentation"
	"go.yaml.in/yaml/v3"
)

type object = map[string]any

func obj(m object, key string) object {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	v := object{}
	m[key] = v
	return v
}
func syncSchema(schema object, t reflect.Type, depth int) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(api.LayoutItem{}) && depth >= 18 {
		schema["type"] = "object"
		schema["x-kubernetes-preserve-unknown-fields"] = true
		delete(schema, "properties")
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		schema["type"] = "object"
		delete(schema, "x-kubernetes-preserve-unknown-fields")
		props := obj(schema, "properties")
		keep := map[string]bool{}
		var required []string
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			parts := strings.Split(tag, ",")
			key := parts[0]
			if key == "" || key == "-" {
				continue
			}
			keep[key] = true
			p := obj(props, key)
			syncSchema(p, f.Type, depth+1)
			if values := api.EnumValues[t.Name()+"."+key]; len(values) > 0 {
				p["enum"] = values
			}
			if len(parts) < 2 || parts[1] != "omitempty" {
				required = append(required, key)
			}
		}
		for key := range props {
			if !keep[key] {
				delete(props, key)
			}
		}
		if len(required) > 0 {
			schema["required"] = required
		} else {
			delete(schema, "required")
		}
		if t.Name() == "ChartSpec" {
			if depth == 0 {
				schema["x-kubernetes-validations"] = []any{object{"rule": "[has(self.metric), has(self.series), has(self.combine), has(self.meters), has(self.geo)].filter(x, x).size() == 1", "message": "a chart needs exactly one source"}}
			} else {
				delete(schema, "x-kubernetes-validations")
			}
		}
		switch t {
		case reflect.TypeOf(api.FamilyRef{}), reflect.TypeOf(api.SeriesRef{}), reflect.TypeOf(api.Where{}), reflect.TypeOf(api.Enrich{}):
			// Omission selects every job; there is no wildcard spelling.
			job := obj(props, "job")
			delete(job, "default")
			job["pattern"] = `^([^*].*|\*.+)?$`
		}
		if t == reflect.TypeOf(api.PrometheusSource{}) {
			schema["x-kubernetes-validations"] = []any{object{"rule": "has(self.url) != has(self.ref)", "message": "choose exactly one query URL or Prometheus ref"}}
		}
		if t == reflect.TypeOf(api.SourceTenancy{}) {
			obj(obj(schema, "properties"), "namespaceLabel")["pattern"] = "^[a-zA-Z_][a-zA-Z0-9_]*$"
		}
	case reflect.Slice:
		schema["type"] = "array"
		if t.Elem() == reflect.TypeOf(api.LayoutItem{}) {
			schema["maxItems"] = 64
		}
		syncSchema(obj(schema, "items"), t.Elem(), depth+1)
	case reflect.Map:
		schema["type"] = "object"
		if t.Elem() == reflect.TypeOf(api.Matcher{}) {
			schema["x-kubernetes-preserve-unknown-fields"] = true
			delete(schema, "additionalProperties")
			return
		}
		syncSchema(obj(schema, "additionalProperties"), t.Elem(), depth+1)
	case reflect.String:
		schema["type"] = "string"
	case reflect.Bool:
		schema["type"] = "boolean"
	case reflect.Int, reflect.Int64:
		schema["type"] = "integer"
	case reflect.Float64:
		schema["type"] = "number"
	default:
		panic(fmt.Sprintf("unsupported schema type %v", t))
	}
}
func main() {
	write := flag.Bool("write", false, "write generated schema and browser metadata")
	check := flag.Bool("check", false, "check generated files (default)")
	flag.Parse()
	if *write && *check {
		panic("choose -check or -write")
	}
	path := "chart/crds/anafarg.codemowers.io.yaml"
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	out.WriteString("# Code generated from internal/api/v1alpha1 Go types. Run make generate-schema.\n")
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	byName := map[string]object{}
	for {
		var resource object
		err = decoder.Decode(&resource)
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		byName[obj(resource, "metadata")["name"].(string)] = resource
	}
	definitions := []struct {
		kind, plural, scope string
		typ                 reflect.Type
	}{
		{"ClusterChart", "clustercharts", "Cluster", reflect.TypeOf(api.ChartSpec{})},
		{"ClusterDashboard", "clusterdashboards", "Cluster", reflect.TypeOf(api.DashboardSpec{})},
		{"ClusterDashboardLink", "clusterdashboardlinks", "Cluster", reflect.TypeOf(api.LinkSpec{})},
		{"DashboardLink", "dashboardlinks", "Namespaced", reflect.TypeOf(api.LinkSpec{})},
		{"DataSource", "datasources", "Namespaced", reflect.TypeOf(api.DataSourceSpec{})},
		{"ClusterDataSource", "clusterdatasources", "Cluster", reflect.TypeOf(api.DataSourceSpec{})},
	}
	for _, definition := range definitions {
		name := definition.plural + "." + api.Group
		resource := byName[name]
		if resource == nil {
			resource = newCRD(definition.kind, definition.plural, definition.scope)
		}
		spec := obj(resource, "spec")
		spec["scope"] = definition.scope
		typ := definition.typ
		versions := spec["versions"].([]any)
		for _, version := range versions {
			v := version.(map[string]any)
			root := obj(obj(v, "schema"), "openAPIV3Schema")
			properties := obj(root, "properties")
			spec := obj(properties, "spec")
			syncSchema(spec, typ, 0)
			if typ == reflect.TypeOf(api.LinkSpec{}) {
				syncSchema(obj(properties, "status"), reflect.TypeOf(api.LinkStatus{}), 0)
				v["subresources"] = object{"status": object{}}
			}
			switch name {
			case "clusterdashboardlinks.anafarg.codemowers.io":
				spec["x-kubernetes-validations"] = []any{
					object{"rule": "has(self.scope)", "message": "scope is required: {all: true} or {namespaces: [...]}"},
				}
				obj(obj(spec, "properties"), "scope")["x-kubernetes-validations"] = []any{
					object{"rule": "(has(self.all) && self.all) != (has(self.namespaces) && size(self.namespaces) > 0)", "message": "scope takes exactly one of all or namespaces"},
				}
			case "dashboardlinks.anafarg.codemowers.io":
				spec["x-kubernetes-validations"] = []any{
					object{"rule": "!has(self.scope)", "message": "a DashboardLink is scoped to its own namespace and takes no scope"},
				}
			}
		}
		if err = encoder.Encode(resource); err != nil {
			panic(err)
		}
	}
	encoder.Close()
	failed := false
	output := func(path string, data []byte) {
		old, _ := os.ReadFile(path)
		if bytes.Equal(old, data) {
			return
		}
		if *write {
			if err := os.WriteFile(path, data, 0644); err != nil {
				panic(err)
			}
			fmt.Println(path)
		} else {
			fmt.Fprintln(os.Stderr, path+": generated schema is stale; run make generate-schema")
			failed = true
		}
	}
	output(path, out.Bytes())
	roles := map[string]any{}
	for _, name := range presentation.Roles {
		r := presentation.Role(name)
		roles[name] = object{"reference": r.Reference(), "mirror": r.Mirrored(), "color": r.Color(), "fill": r.Fill(), "layer": r.Layer()}
	}
	modes, _ := json.Marshal(api.RenderModes)
	roleJSON, _ := json.Marshal(roles)
	js := []byte("// Code generated by anafarg-schema.\nexport const renderModes = " + string(modes) + ";\nexport const seriesRoles = " + string(roleJSON) + ";\n")
	output("ui/chart-schema.js", js)
	if failed {
		os.Exit(1)
	}
}

func newCRD(kind, plural, scope string) object {
	properties := object{"apiVersion": object{"type": "string"}, "kind": object{"type": "string"}, "metadata": object{"type": "object"}, "spec": object{"type": "object"}}
	version := object{"name": api.Version, "served": true, "storage": true, "schema": object{"openAPIV3Schema": object{"type": "object", "properties": properties, "required": []string{"spec"}}}}
	spec := object{"group": api.Group, "names": object{"kind": kind, "listKind": kind + "List", "plural": plural, "singular": strings.ToLower(kind)}, "scope": scope, "versions": []any{version}}
	return object{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": object{"name": plural + "." + api.Group}, "spec": spec}
}
