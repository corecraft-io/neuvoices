package pronounce

import "testing"

func TestReplace(t *testing.T) {
	dict := map[string]string{"A股": "诶股"}
	if got := Replace("A股市场今天大涨。", dict); got != "诶股市场今天大涨。" {
		t.Fatalf("replace=%q", got)
	}
	if got := Replace("A股市场", nil); got != "A股市场" {
		t.Fatalf("nil dict changed text: %q", got)
	}
}

func TestReplaceLongestMatchAndNoCascade(t *testing.T) {
	dict := map[string]string{
		"A":  "诶",
		"A股": "诶股",
		"诶股": "X", // 单次扫描，不应把替换结果再次替换
	}
	if got := Replace("A股市场", dict); got != "诶股市场" {
		t.Fatalf("longest match / no cascade: %q", got)
	}
	if got := Replace("A股和A", map[string]string{"A": "诶", "A股": "诶股"}); got != "诶股和诶" {
		t.Fatalf("mixed replace: %q", got)
	}
}

func TestParseJSON(t *testing.T) {
	got, err := ParseJSON(`{"A股":"诶股","B股":"必股"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got["A股"] != "诶股" || got["B股"] != "必股" {
		t.Fatalf("parsed=%v", got)
	}
	if _, err := ParseJSON(`not json`); err == nil {
		t.Fatal("expected error for invalid json")
	}
	if _, err := ParseJSON(`{"A股":""}`); err == nil {
		t.Fatal("expected error for empty pronunciation")
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(map[string]string{"A股": "诶股"}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(map[string]string{"": "诶"}); err == nil {
		t.Fatal("empty source should fail")
	}
	if err := Validate(map[string]string{"A股": " "}); err == nil {
		t.Fatal("blank target should fail")
	}
}
