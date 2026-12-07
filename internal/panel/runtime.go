package panel

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/prom"
)

type RuntimeMetadata struct {
	Pods, Created, ReplicaSets []prom.Series
}

type podEpoch struct {
	frame.PodEpoch
	last int64
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func runtimeEpochs(m RuntimeMetadata) map[string][]*podEpoch {
	byUID := map[string]*podEpoch{}
	byPod := map[string][]*podEpoch{}
	for _, series := range m.Pods {
		l := series.Labels
		uid := l["uid"]
		if uid == "" {
			continue
		} // A name alone cannot identify a pod incarnation.
		key := l["namespace"] + "\x00" + uid
		e := byUID[key]
		if e == nil {
			e = &podEpoch{PodEpoch: frame.PodEpoch{Namespace: l["namespace"], Pod: l["pod"], UID: uid, Node: l["node"], Kind: l["created_by_kind"], Controller: l["created_by_name"]}}
			byUID[key] = e
			podKey := e.Namespace + "\x00" + e.Pod
			byPod[podKey] = append(byPod[podKey], e)
		}
		for _, p := range series.Points {
			if p.V == 1 && p.T > e.last {
				e.last = p.T
			}
		}
	}
	for _, series := range m.Created {
		e := byUID[series.Labels["namespace"]+"\x00"+series.Labels["uid"]]
		if e == nil {
			continue
		}
		for _, p := range series.Points {
			if finite(p.V) && p.V > 0 {
				e.Created = int64(math.Round(p.V * 1000))
				break
			}
		}
	}
	owners := map[string]string{}
	for _, series := range m.ReplicaSets {
		l := series.Labels
		if l["owner_kind"] != "Deployment" || l["owner_is_controller"] != "true" {
			continue
		}
		for _, p := range series.Points {
			if p.V == 1 {
				owners[l["namespace"]+"\x00"+l["replicaset"]] = l["owner_name"]
				break
			}
		}
	}
	for _, e := range byUID {
		if e.Kind == "ReplicaSet" {
			e.ReplicaSet = e.Controller
			if deployment := owners[e.Namespace+"\x00"+e.Controller]; deployment != "" {
				e.Kind, e.Controller = "Deployment", deployment
			}
		}
	}
	for _, epochs := range byPod {
		sort.Slice(epochs, func(i, j int) bool { return epochs[i].Created < epochs[j].Created })
	}
	return byPod
}

type runtimeLife struct {
	name, group, identity string
	epoch                 *podEpoch
	labels                map[string]string
	segments              []frame.Segment
	from, to              int64
}

// Timestamp intervals share layout, duration labels and rendering. Process
// timestamps additionally use Pod lifetimes to pack logical replica lanes.
func buildTimestampIntervals(in *Input, f *frame.Frame) {
	activity := in.Plan.Family.Activity
	epochs := runtimeEpochs(in.Runtime)
	step := in.Step.Milliseconds()
	lives := map[string]*runtimeLife{}
	for _, result := range in.Results {
		for _, series := range result {
			l := series.Labels
			for _, p := range series.Points {
				if !finite(p.V) || p.V <= 0 || p.V*1000 > float64(p.T) {
					continue
				}
				since := int64(math.Round(p.V * 1000))
				var epoch *podEpoch
				for _, e := range epochs[l["namespace"]+"\x00"+l["pod"]] {
					if l["uid"] != "" && l["uid"] != e.UID {
						continue
					}
					if e.Created > p.T || (e.Created > 0 && since+1000 < e.Created) || p.T > e.last+max(step, 5*60*1000) {
						continue
					}
					if epoch == nil || e.Created > epoch.Created {
						epoch = e
					}
				}
				identity, group, name := runtimeIdentity(l, epoch)
				if activity {
					identity, group, name = l.Key(), l.Key(), ""
				}
				life := lives[identity]
				if life == nil {
					life = &runtimeLife{identity: identity, group: group, name: name, epoch: epoch, labels: l.Clone()}
					lives[identity] = life
				}
				from, to := max(f.Start, since), min(f.End, p.T+step)
				if epoch != nil && epoch.Created > from {
					from = epoch.Created
				}
				if from >= to {
					continue
				}
				found := false
				for i := range life.segments {
					if life.segments[i].Since == since && (!activity || p.T <= life.segments[i].To) {
						life.segments[i].From = min(life.segments[i].From, from)
						life.segments[i].To = max(life.segments[i].To, to)
						found = true
						break
					}
				}
				if !found {
					seg := frame.Segment{From: from, To: to, Since: since, State: "running"}
					if activity {
						seg.State = "active"
						if n := len(life.segments); n > 0 && life.segments[n-1].Since == since {
							seg.From = max(seg.From, p.T)
						}
					}
					if epoch != nil {
						seg.Epoch = &epoch.PodEpoch
					} else if l["pod"] != "" {
						seg.Epoch = &frame.PodEpoch{Namespace: l["namespace"], Pod: l["pod"], UID: l["uid"], Node: l["node"]}
					}
					life.segments = append(life.segments, seg)
				}
			}
		}
	}
	groups := map[string][]*runtimeLife{}
	for _, life := range lives {
		if len(life.segments) == 0 {
			continue
		}
		sort.Slice(life.segments, func(i, j int) bool { return life.segments[i].Since < life.segments[j].Since })
		for i := 0; i+1 < len(life.segments); i++ {
			life.segments[i].To = min(life.segments[i].To, life.segments[i+1].From)
		}
		life.from, life.to = life.segments[0].From, life.segments[len(life.segments)-1].To
		if life.epoch != nil {
			if life.epoch.Created > 0 {
				life.from = max(f.Start, life.epoch.Created)
			}
			life.to = max(life.to, min(f.End, life.epoch.last+step))
		}
		groups[life.group] = append(groups[life.group], life)
	}
	st := &frame.States{Runtime: in.Plan.Family.Runtime && !activity}
	for _, key := range sortedRuntimeKeys(groups) {
		group := groups[key]
		sort.Slice(group, func(i, j int) bool {
			if group[i].from != group[j].from {
				return group[i].from < group[j].from
			}
			return group[i].identity < group[j].identity
		})
		var lanes []frame.StateRow
		var ends []int64
		for _, life := range group {
			lane := -1
			for i, end := range ends {
				if end <= life.from {
					lane = i
					break
				}
			}
			if lane < 0 {
				lane = len(lanes)
				lanes = append(lanes, frame.StateRow{Name: life.name, Labels: life.labels})
				ends = append(ends, 0)
			}
			lanes[lane].Segments = append(lanes[lane].Segments, life.segments...)
			ends[lane] = life.to
		}
		for i := range lanes {
			if len(lanes) > 1 {
				lanes[i].Name += fmt.Sprintf(" · lane %d", i+1)
			}
			for j := range lanes[i].Segments {
				lanes[i].Segments[j].Color = runtimeColor(len(lanes[i].Segments) - 1 - j)
			}
			if activity {
				lanes[i].Current = "active"
			}
			st.Rows = append(st.Rows, lanes[i])
		}
	}
	sets := make([]map[string]string, len(st.Rows))
	for i, row := range st.Rows {
		sets[i] = row.Labels
	}
	f.Warnings = append(f.Warnings, enrich(in.Plan.Enrich, in.Info, sets)...)
	for i, name := range names(sets, in.Job, in.Spec.Legend, f.Title) {
		if activity || !in.Plan.Family.Runtime || (sets[i]["pod"] == "" && sets[i]["node"] == "") {
			st.Rows[i].Name = name
		}
	}
	if activity {
		sets := make([]map[string]string, len(st.Rows))
		lines := make([]frame.Line, len(st.Rows))
		for i, row := range st.Rows {
			sets[i] = row.Labels
		}
		for i, name := range names(sets, in.Job, in.Spec.Legend, f.Title) {
			st.Rows[i].Name = name
			lines[i] = frame.Line{Name: name, Labels: st.Rows[i].Labels}
		}
		assignColors(in, lines, make([]string, len(lines)))
		for i := range st.Rows {
			for j := range st.Rows[i].Segments {
				st.Rows[i].Segments[j].Color = lines[i].Color
			}
		}
		sort.SliceStable(st.Rows, func(i, j int) bool { return st.Rows[i].Name < st.Rows[j].Name })
	}
	// Rendering limits visible lanes; detail filters must retain all entities.
	f.Lines, f.States, f.Kind, f.Timestamp = nil, st, catalog.KindState, false
}

func sortedRuntimeKeys(groups map[string][]*runtimeLife) []string {
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func runtimeIdentity(l prom.Labels, e *podEpoch) (identity, group, name string) {
	process := l["container"]
	// Preserve genuine process dimensions, while discarding transport identity.
	var dimensions []string
	for k, v := range l {
		if labelpolicy.Transport(k) || k == "instance" || k == "namespace" || k == "pod" || k == "uid" || k == "node" || k == "container" {
			continue
		}
		dimensions = append(dimensions, k+"="+v)
	}
	sort.Strings(dimensions)
	suffix := "\x00" + process + "\x00" + strings.Join(dimensions, "\x00")
	if e != nil {
		identity = e.Namespace + "\x00" + e.UID + suffix
		name = e.Namespace + " / " + e.Kind + " / " + e.Controller
		group = name + suffix
		switch e.Kind {
		case "StatefulSet":
			ordinal := strings.TrimPrefix(e.Pod, e.Controller+"-")
			if number, err := strconv.ParseUint(ordinal, 10, 32); err == nil {
				name += " · " + ordinal
				group += fmt.Sprintf("\x00%010d", number)
			} else {
				name += " · " + e.Pod
				group += "\x00" + e.Pod
			}
		case "DaemonSet":
			node := e.Node
			if node == "" {
				node = e.Pod
			}
			name += " · " + node
			group += "\x00" + node
		case "Deployment": // The packing step assigns temporary replica lanes.
		default:
			name = e.Namespace + " / " + e.Pod
			group = identity
		}
	} else {
		switch {
		case l["pod"] != "":
			name = l["namespace"] + " / " + l["pod"]
			identity = name + "\x00" + l["uid"] + suffix
		case l["node"] != "":
			name = l["node"]
			identity = name + suffix
		default:
			name = l["instance"]
			identity = name + suffix
		}
		group = identity
	}
	if process != "" {
		name += " · " + process
	}
	if len(dimensions) > 0 {
		name += " · " + strings.Join(dimensions, " · ")
	}
	return
}

func runtimeColor(age int) string {
	if age == 0 {
		return "#6ee7a0"
	}
	if age == 1 {
		return "#fde047"
	}
	if age%2 == 0 {
		return "#fdba74"
	}
	return "#fda4af"
}
