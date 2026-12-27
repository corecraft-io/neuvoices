// Package pronounce 提供合成前的可配置发音替换词典（原文 → 读法）。
// 替换只影响送入 TTS 的文本，不改变前端展示的原文。
package pronounce

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Replace 按最长原文优先做单次扫描替换；替换结果不会被再次匹配。
// 例如 dict={"A股":"诶股"}，则 "A股市场" → "诶股市场"。
func Replace(text string, dict map[string]string) string {
	if text == "" || len(dict) == 0 {
		return text
	}
	type pair struct{ from, to string }
	pairs := make([]pair, 0, len(dict))
	for from, to := range dict {
		if from == "" || to == "" {
			continue
		}
		pairs = append(pairs, pair{from: from, to: to})
	}
	if len(pairs) == 0 {
		return text
	}
	sort.Slice(pairs, func(i, j int) bool {
		li, lj := utf8.RuneCountInString(pairs[i].from), utf8.RuneCountInString(pairs[j].from)
		if li != lj {
			return li > lj
		}
		if len(pairs[i].from) != len(pairs[j].from) {
			return len(pairs[i].from) > len(pairs[j].from)
		}
		return pairs[i].from < pairs[j].from
	})
	oldnew := make([]string, 0, len(pairs)*2)
	for _, p := range pairs {
		oldnew = append(oldnew, p.from, p.to)
	}
	return strings.NewReplacer(oldnew...).Replace(text)
}

// ParseJSON 解析 JSON 对象形式的词典，例如 {"A股":"诶股"}。
func ParseJSON(raw string) (map[string]string, error) {
	var dict map[string]string
	if err := json.Unmarshal([]byte(raw), &dict); err != nil {
		return nil, fmt.Errorf(`应为 JSON 对象（如 {"A股":"诶股"}）: %w`, err)
	}
	if dict == nil {
		dict = map[string]string{}
	}
	if err := Validate(dict); err != nil {
		return nil, err
	}
	return dict, nil
}

// Validate 校验词典的键和值均非空。
func Validate(dict map[string]string) error {
	for from, to := range dict {
		if strings.TrimSpace(from) == "" {
			return fmt.Errorf("原文不能为空")
		}
		if strings.TrimSpace(to) == "" {
			return fmt.Errorf("原文 %q 的读法不能为空", from)
		}
	}
	return nil
}
