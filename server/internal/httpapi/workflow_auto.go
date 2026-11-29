// workflow_auto.go — 从 prompt 输出契约自动推导字段级依赖（替代人工 overlay 的字段部分）。
package httpapi

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"pivotpath/server/internal/config"
)

type autoNode struct {
	id, slot string
	in, out  []string
	body     string
}

var jsonKeyRe = regexp.MustCompile(`"([a-zA-Z_][a-zA-Z0-9_]{1,30})"\s*:`)

// extractFields 从 prompt task 文本里抽取输出 JSON 的顶层字段（找不到 JSON 时退回 key 正则）。
func extractFields(body string) []string {
	start := strings.Index(body, "{")
	if start >= 0 {
		depth := 0
		for i := start; i < len(body); i++ {
			switch body[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					var m map[string]any
					if err := json.Unmarshal([]byte(body[start:i+1]), &m); err == nil {
						out := make([]string, 0, len(m))
						for k, v := range m {
							if arr, ok := v.([]any); ok && len(arr) > 0 {
								if first, ok := arr[0].(map[string]any); ok {
									for kk := range first {
										out = append(out, k+"[]."+kk)
									}
									continue
								}
							}
							out = append(out, k)
						}
						sort.Strings(out)
						return out
					}
					break
				}
			}
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, m := range jsonKeyRe.FindAllStringSubmatch(body, 20) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

// buildAutoNodes 为图节点补自动化字段（in/out/body），consumes 由字段名匹配生成。
func (s *Server) buildAutoNodes(nodes []map[string]any) map[string]nodeDetail {
	slots := s.Cfg.Slots()
	autos := map[string]*autoNode{}
	for _, n := range nodes {
		id, _ := n["id"].(string)
		slot, _ := n["slot"].(string)
		if slot == "" {
			continue
		}
		sl, ok := slots[strings.ToLower(slot)]
		if !ok {
			sl = slots[slot]
		}
		if sl == nil || sl.Status == "retired" {
			continue
		}
		body := ""
		for _, sec := range sl.Sections {
			body += sec.Body + "\n"
		}
		a := &autoNode{id: id, slot: slot, in: sl.Variables, out: extractFields(body), body: body}
		autos[id] = a
	}
	details := map[string]nodeDetail{}
	for id, a := range autos {
		cons := []string{}
		for uid, u := range autos {
			if uid == id {
				continue
			}
			for _, f := range u.out {
				key := strings.ToLower(strings.TrimSuffix(f, "[]"))
				if len(key) < 3 {
					continue
				}
				if strings.Contains(strings.ToLower(a.body), key) || containsFold(a.in, key) {
					cons = append(cons, uid+":"+f)
					break
				}
			}
		}
		sort.Strings(cons)
		if len(cons) > 6 {
			cons = cons[:6]
		}
		det := nodeDetail{FieldsIn: a.in, FieldsOut: a.out, Consumes: cons}
		if refs := s.declaredDeps(a.slot); len(refs) > 0 {
			det.Consumes = refs
		}
		details[id] = det
	}
	return details
}

func containsFold(list []string, key string) bool {
	for _, x := range list {
		if strings.EqualFold(x, key) {
			return true
		}
	}
	return false
}

var _ config.Slot

// declaredDeps 读取 prompt JSON 的 depends_on（显式字段引用，优先于启发式）。
func (s *Server) declaredDeps(slot string) []string {
	raw, ok := s.Cfg.SlotRaw(strings.ToLower(slot))
	if !ok {
		raw, ok = s.Cfg.SlotRaw(slot)
	}
	if !ok {
		return nil
	}
	var doc struct {
		DependsOn []string `json:"depends_on"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc.DependsOn
}
