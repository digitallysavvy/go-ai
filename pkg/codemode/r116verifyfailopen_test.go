package codemode

import "testing"

// Contract: assertNoDynamicImport rejects every source in which the engine's
// parser sees an ImportCall. Cases where `/` after `}` is a division, not a
// regex start, hide the call from a tokenizer that treats `}` as "regex may
// follow".
func TestR116verifyfailopenDynamicImportAfterBraceDivision(t *testing.T) {
	for name, src := range map[string]string{
		"object literal divided":    `var a = {} / import("qjs:std") / 1;`,
		"object literal divided 2":  `var a = {x:1} / import("qjs:std") / 1;`,
		"class expr divided":        `var a = class {} / import("qjs:std") / 1;`,
		"function expr divided":     `var a = function(){} / import("qjs:std") / 1;`,
		"arrow body divided":        `var a = (() => {}) / import("qjs:std") / 1;`,
		"template tail divided":     "var a = `x` / import(\"qjs:std\") / 1;",
		"after paren":               `var a = (1) / import("qjs:std") / 1;`,
		"after bracket":             `var a = [1] / import("qjs:std") / 1;`,
		"postfix":                   `var n=1; var a = n++ / import("qjs:std") / 1;`,
		"after ident":               `var n=1; var a = n / import("qjs:std") / 1;`,
		"after number":              `var a = 1 / import("qjs:std") / 1;`,
		"after this":                `var a = this / import("qjs:std") / 1;`,
		"after keyword-like prop":   `var o={}; var a = o.return / import("qjs:std") / 1;`,
		"after super prop":          `var o={}; var a = o.of / import("qjs:std") / 1;`,
		"after regex then div":      `var a = /x/ / import("qjs:std") / 1;`,
		"after template w/ brace":   "var a = `${1}` / import(\"qjs:std\") / 1;",
		"after closing brace of if": `if (1) {} /import("qjs:std")/ 1;`,
		"after object in call args": `f({}) / import("qjs:std") / 1;`,
		"after nested obj in array": `var a = [{}] / import("qjs:std") / 1;`,
		"after async arrow":         `var a = async () => {}; a / import("qjs:std") / 1;`,
		"after getter obj":          `var a = {get x(){return 1}} / import("qjs:std") / 1;`,
		"after yield":               `function* g(){ var a = yield / import("qjs:std") / 1; }`,
		"after await in async":      `async function g(){ var a = await / import("qjs:std") / 1; }`,
		"jsx-like":                  `var a = <T>{} / import("qjs:std") / 1;`,
		"after ternary":             `var a = 1 ? {} : {} / import("qjs:std") / 1;`,
	} {
		if err := assertNoDynamicImport(src); err == nil {
			t.Errorf("import call hidden from the check (%s): %s", name, src)
		}
	}
}
