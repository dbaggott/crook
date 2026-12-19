package inbox

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const protocolDir = "../../protocol"

// schema compiles protocol/<name>.schema.json, which may refer to the other
// schemas there by their $id.
func schema(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	files, err := filepath.Glob(filepath.Join(protocolDir, "*.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		fid, _ := doc.(map[string]any)["$id"].(string)
		if err := c.AddResource(fid, doc); err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == name+".schema.json" {
			id = fid
		}
	}
	s, err := c.Compile(id)
	if err != nil {
		t.Fatalf("compile %s: %v", name, err)
	}
	return s
}

func validate(t *testing.T, s *jsonschema.Schema, data []byte) error {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// Every example under protocol/examples/ is named <schema>.json or
// <schema>.<case>.json. Each validates against its schema and decodes into
// its Go type with no field left over.
func TestExamples(t *testing.T) {
	types := map[string]func() any{
		"item-list":    func() any { return &ItemList{} },
		"ask-label":    func() any { return &AskLabel{} },
		"prompt-label": func() any { return &PromptLabel{} },
		"act-result":   func() any { return &ActResult{} },
		"act-request":  func() any { return &ActRequest{} },
		"event":        func() any { return &Event{} },

		"register-request":   func() any { return &RegisterRequest{} },
		"unregister-request": func() any { return &UnregisterRequest{} },
	}
	files, err := filepath.Glob(filepath.Join(protocolDir, "examples", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	seen := map[string]bool{}
	for _, file := range files {
		name, _, _ := strings.Cut(filepath.Base(file), ".")
		t.Run(filepath.Base(file), func(t *testing.T) {
			newT, ok := types[name]
			if !ok {
				t.Fatalf("no schema named %s", name)
			}
			seen[name] = true
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := validate(t, schema(t, name), data); err != nil {
				t.Errorf("schema: %v", err)
			}
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			if err := dec.Decode(newT()); err != nil {
				t.Errorf("decode: %v", err)
			}
			if name == "ask-label" {
				if _, err := ParseAskLabel(string(data)); err != nil {
					t.Errorf("ParseAskLabel: %v", err)
				}
			}
			if name == "prompt-label" {
				if _, err := ParsePromptLabel(string(data)); err != nil {
					t.Errorf("ParsePromptLabel: %v", err)
				}
			}
			if name == "act-request" {
				var r ActRequest
				if err := json.Unmarshal(data, &r); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Press(); err != nil {
					t.Errorf("Press: %v", err)
				}
			}
		})
	}
	for name := range types {
		if !seen[name] {
			t.Errorf("no example for %s", name)
		}
	}
}

func example(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(protocolDir, "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The examples of a blocked card are the cards of the prompts they were made
// from, so that they show what the core answers.
func TestPickerExamples(t *testing.T) {
	prompt := blockedOn(readScreen(t, "screen-claude-code-prompt-first.txt"))
	prompt.terms["t1"].Foreground.Pid = 48810
	prompt.terms["t1"].Labels[PromptLabelKey] = string(example(t, "prompt-label.json"))
	for name, f := range map[string]*fakeHC{
		"item-list.picker.json": blockedOn(readScreen(t, "screen-claude-code-ask.txt")),
		"item-list.prompt.json": prompt,
	} {
		var list ItemList
		if err := json.Unmarshal(example(t, name), &list); err != nil {
			t.Fatal(err)
		}
		it := items(t, f)[0]
		it.Actions[len(it.Actions)-1].Target.Terminal = list.Items[0].Agent.Address
		if got := list.Items[0]; !reflect.DeepEqual(got.Asks, it.Asks) || !reflect.DeepEqual(got.Actions, it.Actions) {
			t.Errorf("%s has\n%+v\nand the core answers\n%+v", name, got, it)
		}
	}
}

func TestLsOutputValidates(t *testing.T) {
	blocked := agent("t4", StateBlocked, 3, nil)
	blocked.Status.Msg = "Pick one"
	f := newFakeHC(
		agent("t1", StateDone, 7, map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}),
		agent("t2", StateIdle, 2, nil),
		agent("t3", StateIdle, 2, map[string]string{AskLabelKey: "{"}),
		blocked,
		agent("t5", StateError, 4, nil),
		agent("t6", StateBlocked, 4, nil),
		agent("t7", StateWorking, 4, map[string]string{AskLabelKey: writerLabel(t, 9, true)}),
	)
	f.unreadable["t4"] = "unavailable"
	f.screens["t2"] = "done\n"
	f.screens["t5"] = "failed\n"
	f.screens["t6"] = readScreen(t, "screen-claude-code-question.txt")
	its := items(t, f)
	if len(its) != 7 {
		t.Fatalf("got %d items, want 7", len(its))
	}
	options, typed := 0, 0
	for _, a := range its[5].Asks[0].Actions {
		if strings.HasPrefix(a.ID, "option-") {
			options++
			if a.Input == InputText {
				typed++
			}
		}
	}
	if options != 4 || typed != 1 {
		t.Fatalf("picker item has %d option buttons, %d of them typed, want 4 and 1", options, typed)
	}
	data, err := json.Marshal(ItemList{Version: ProtocolVersion, Items: its})
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, schema(t, "item-list"), data); err != nil {
		t.Errorf("ls output fails the schema: %v\n%s", err, data)
	}
}

// ParseAskLabel and the schema accept and refuse the same labels.
func TestAskLabelAgreesWithSchema(t *testing.T) {
	s := schema(t, "ask-label")
	cases := []string{
		`{"version":1,"writer":"w","pid":7,"turn":0,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"https://x.y/z","command":"c","options":["a"]}]}`,
		`{"version":2,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"","pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":-1,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3.0,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3e0,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3.5,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":1e30,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":9007199254740991,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":9007199254740991.0,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":9007199254740992,"ended":true,"asks":[]}`,
		`{"version":1.0,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":"3","ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":null,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[],"extra":1}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"blocked","text":"t"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":""}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"ftp://x"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"https:///x"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","more":1}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]}}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]} {}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"HTTPS://x.y"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"http://?q"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":false,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":null,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":1,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":"true","asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"pr-42"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"A.b_c-9"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":""}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"a:b"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"a b"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":null}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":42}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef01234567"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789ABCDEF0123456789ABCDEF01234567"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef0123456"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef012345670"}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":""}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":null}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":42}]}`,
		`{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":" 0123456789abcdef0123456789abcdef01234567"}]}`,
		`{"version":1,"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":2147483647,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":2147483648,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":0,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":-7,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7.0,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":7.5,"turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":"7","turn":3,"ended":true,"asks":[]}`,
		`{"version":1,"writer":"w","pid":null,"turn":3,"ended":true,"asks":[]}`,
	}
	for _, c := range cases {
		schemaOK := validate(t, s, []byte(c)) == nil
		_, err := ParseAskLabel(c)
		if schemaOK != (err == nil) {
			t.Errorf("%s: schema accepts=%v, ParseAskLabel err=%v", c, schemaOK, err)
		}
	}
}

// ParsePromptLabel and the schema accept and refuse the same labels.
func TestPromptLabelAgreesWithSchema(t *testing.T) {
	s := schema(t, "prompt-label")
	const question = `{"text":"t","header":"h","options":["a","b"],"multiSelect":false,"preview":false}`
	label := func(questions string) string {
		return `{"version":1,"writer":"w","pid":7,"id":"toolu_1","questions":` + questions + `}`
	}
	accepted := []string{
		label(`[` + question + `]`),
		label(`[` + question + `,` + question + `]`),
		label(`[{"text":"t","header":"","options":[],"multiSelect":true,"preview":true}]`),
	}
	refused := []string{
		label(`[]`),
		label(`null`),
		label(`[` + question + `],"extra":1`),
		label(`[{"text":"","header":"h","options":["a"],"multiSelect":false,"preview":false}]`),
		label(`[{"header":"h","options":["a"],"multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","options":["a"],"multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","header":"h","multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","header":"h","options":null,"multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","header":"h","options":["a",""],"multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","header":"h","options":["a",null],"multiSelect":false,"preview":false}]`),
		label(`[{"text":"t","header":"h","options":["a"],"preview":false}]`),
		label(`[{"text":"t","header":"h","options":["a"],"multiSelect":false}]`),
		label(`[{"text":"t","header":"h","options":["a"],"multiSelect":1,"preview":false}]`),
		label(`[{"text":"t","header":"h","options":["a"],"multiSelect":false,"preview":false,"more":1}]`),
		`{"version":1,"writer":"w","pid":7,"id":"toolu_1"}`,
		`{"version":2,"writer":"w","pid":7,"id":"toolu_1","questions":[` + question + `]}`,
		`{"version":1,"writer":"","pid":7,"id":"toolu_1","questions":[` + question + `]}`,
		`{"version":1,"writer":"w","pid":0,"id":"toolu_1","questions":[` + question + `]}`,
		`{"version":1,"writer":"w","id":"toolu_1","questions":[` + question + `]}`,
		`{"version":1,"writer":"w","pid":7,"questions":[` + question + `]}`,
		`{"version":1,"writer":"w","pid":7,"id":"","questions":[` + question + `]}`,
		`{"version":1,"writer":"w","pid":7,"id":"a:b","questions":[` + question + `]}`,
	}
	for want, cases := range map[bool][]string{true: accepted, false: refused} {
		for _, c := range cases {
			_, err := ParsePromptLabel(c)
			if schemaOK := validate(t, s, []byte(c)) == nil; schemaOK != want || (err == nil) != want {
				t.Errorf("%s: schema accepts=%v, ParsePromptLabel err=%v, want accepted=%v", c, schemaOK, err, want)
			}
		}
	}
}

// A label must say whether its turn has ended, and an ask's id holds no `:`,
// which separates the parts of an item id.
func TestAskLabelEndedAndID(t *testing.T) {
	s := schema(t, "ask-label")
	if _, err := ParseAskLabel(`{"version":1,"writer":"w","pid":7,"turn":3,"asks":[]}`); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("no ended: err = %v, want one naming ended", err)
	}
	label := func(id string) string {
		return `{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":` + id + `}]}`
	}
	l, err := ParseAskLabel(label(`"pr-42"`))
	if err != nil || l.Asks[0].ID != "pr-42" {
		t.Errorf("id pr-42: ask = %+v, err = %v", l.Asks, err)
	}
	if err := validate(t, s, []byte(label(`"pr-42"`))); err != nil {
		t.Errorf("schema refuses id pr-42: %v", err)
	}
	for _, bad := range []string{`"a:b"`, `""`, `"a b"`, `null`, `42`} {
		if _, err := ParseAskLabel(label(bad)); err == nil || !strings.Contains(err.Error(), "id") {
			t.Errorf("id %s: err = %v, want one naming id", bad, err)
		}
		if validate(t, s, []byte(label(bad))) == nil {
			t.Errorf("schema accepts id %s", bad)
		}
	}
}

// writerFixtures is the folder of labels dnbg-workflow's hooks are tested to
// write, in dnbg-plugins' tests/fixtures/, named by DNBG_WRITER_FIXTURES. The
// fixtures are dnbg-plugins', so its CI runs the tests that read them, against
// the commit of this repo it pins; here they skip.
func writerFixtures(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("DNBG_WRITER_FIXTURES")
	if dir == "" {
		t.Skip("DNBG_WRITER_FIXTURES is unset: the writer's fixtures are dnbg-plugins', whose CI runs this test against a pinned commit of this repo")
	}
	return dir
}

// The labels dnbg-workflow's turn-end hook is tested to write, one per closing
// line, in dnbg-plugins' tests/hooks.bats: each validates and parses.
func TestDnbgTurnEndLabels(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(writerFixtures(t), "inbox-ask", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no labels: %v", err)
	}
	s := schema(t, "ask-label")
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := validate(t, s, data); err != nil {
				t.Errorf("schema: %v", err)
			}
			if _, err := ParseAskLabel(string(data)); err != nil {
				t.Errorf("ParseAskLabel: %v", err)
			}
		})
	}
}

// The label dnbg-workflow's question hook is tested to write, in
// dnbg-plugins' tests/hooks.bats.
func TestDnbgPromptLabel(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(writerFixtures(t), "inbox-prompt", "label.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, schema(t, "prompt-label"), data); err != nil {
		t.Errorf("schema: %v", err)
	}
	if _, err := ParsePromptLabel(string(data)); err != nil {
		t.Errorf("ParsePromptLabel: %v", err)
	}
}

// An ask's head is read when it is a commit SHA, and a label with any other
// head is refused.
func TestAskLabelHead(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	label := func(head string) string {
		return `{"version":1,"writer":"w","pid":7,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":` + head + `}]}`
	}
	l, err := ParseAskLabel(label(`"` + sha + `"`))
	if err != nil || l.Asks[0].Head != sha {
		t.Errorf("head = %+v, %v, want %s", l.Asks, err, sha)
	}
	for _, bad := range []string{`"0123456789ABCDEF0123456789abcdef01234567"`, `"` + sha[:39] + `"`, `""`, `null`, `7`} {
		if _, err := ParseAskLabel(label(bad)); err == nil {
			t.Errorf("head %s: accepted, want refused", bad)
		}
	}
}
