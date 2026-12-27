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
		"item-list":   func() any { return &ItemList{} },
		"report":      func() any { return &Report{} },
		"act-result":  func() any { return &ActResult{} },
		"act-request": func() any { return &ActRequest{} },
		"event":       func() any { return &Event{} },

		"react-request": func() any { return &ReactRequest{} },

		"register-request":       func() any { return &RegisterRequest{} },
		"unregister-request":     func() any { return &UnregisterRequest{} },
		"register-result":        func() any { return &RegisterResult{} },
		"web-register-request":   func() any { return &WebRegisterRequest{} },
		"web-unregister-request": func() any { return &WebUnregisterRequest{} },
		"assistant-state":        func() any { return &AssistantState{} },
		"assistant-request":      func() any { return &AssistantRequest{} },
		"machine-list":           func() any { return &MachineList{} },
		"peer-introduce-request": func() any { return &PeerIntroduceRequest{} },
		"peer-introduce-result":  func() any { return &PeerIntroduceResult{} },
		"peer-confirm-request":   func() any { return &PeerConfirmRequest{} },
		"peer-presence-request":  func() any { return &PeerPresenceRequest{} },
		"peer-assistant-request": func() any { return &PeerAssistantRequest{} },
		"peer-assistant-result":  func() any { return &PeerAssistantResult{} },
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
			if name == "report" {
				if _, err := ParseReport(string(data)); err != nil {
					t.Errorf("ParseReport: %v", err)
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
	prompt := blockedOn(t, readScreen(t, "screen-claude-code-prompt-first.txt"))
	prompt.report("t1", string(example(t, "report.prompt.json")))
	several := blockedOn(t, readScreen(t, "screen-claude-code-multi-first.txt"))
	several.report("t1", string(example(t, "report.several-answers.json")))
	for name, f := range map[string]*fakeHC{
		"item-list.picker.json":          blockedOn(t, readScreen(t, "screen-claude-code-ask.txt")),
		"item-list.prompt.json":          prompt,
		"item-list.several-answers.json": several,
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
	blocked := inTerm("t4", StateBlocked, 3, "")
	blocked.Status.Msg = "Pick one"
	f := newFakeHC(t,
		inTerm("t1", StateDone, 7, reportJSON(t, twoAsks(7))),
		inTerm("t2", StateIdle, 2, ""),
		inTerm("t3", StateIdle, 2, "{"),
		blocked,
		inTerm("t5", StateError, 4, ""),
		inTerm("t6", StateBlocked, 4, ""),
		inTerm("t7", StateWorking, 4, writerReport(t, 9, true)),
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
	data, err := json.Marshal(ItemList{ProtocolVersion: ProtocolVersion, CrookVersion: "dev", Items: its})
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, schema(t, "item-list"), data); err != nil {
		t.Errorf("ls output fails the schema: %v\n%s", err, data)
	}
}

// ParseReport and the schema accept and refuse the same reports.
func TestReportAgreesWithSchema(t *testing.T) {
	s := schema(t, "report")
	cases := []string{
		`{"version":8,"writer":"w","time":1766246400000,"turn":0,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"https://x.y/z","command":"c","options":["a"]}]}`,
		`{"version":1,"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"time":1766246400000,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"","time":1766246400000,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":-1,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3.0,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3e0,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3.5,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":1e30,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":9007199254740991,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":9007199254740991.0,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":9007199254740992,"ended":true,"asks":[]}`,
		`{"version":3.0,"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":"3","ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":null,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[],"extra":1}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"blocked","text":"t"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":""}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"ftp://x"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"https:///x"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","more":1}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[]}}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[]} {}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"HTTPS://x.y"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","subject":"http://?q"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":false,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":null,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":1,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":"true","asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"asks":[]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"pr-42"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"A.b_c-9"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":""}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"a:b"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":"a b"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":null}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":42}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef01234567"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789ABCDEF0123456789ABCDEF01234567"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef0123456"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":"0123456789abcdef0123456789abcdef012345670"}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":""}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":null}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":42}]}`,
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":" 0123456789abcdef0123456789abcdef01234567"}]}`,
		`{"version":8,"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":0,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":-1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1.5,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":"1","turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":9007199254740991,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":9007199254740992,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8.0,"writer":"w","time":1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":8.5,"writer":"w","time":1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":"4","writer":"w","time":1,"turn":3,"ended":true,"asks":[]}`,
		`{"version":3,"writer":"w","turn":3,"ended":true,"asks":[]}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"since":1}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"pid":7}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"harness":"codex","title":"The API","session":{"id":"a:b","folder":"/x","transcript":"/y"}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{"id":"s"}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"harness":""}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"harness":null}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"title":""}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"title":7}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":null}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{"id":""}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{"id":"s","folder":""}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{"id":"s","transcript":null}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":{"id":"s","more":1}}`,
		`{"version":8,"writer":"w","time":1,"turn":3,"ended":true,"asks":[],"session":"s"}`,
	}
	for _, c := range cases {
		schemaOK := validate(t, s, []byte(c)) == nil
		_, err := ParseReport(c)
		if schemaOK != (err == nil) {
			t.Errorf("%s: schema accepts=%v, ParseReport err=%v", c, schemaOK, err)
		}
	}
}

// ParseReport and the schema accept and refuse the same prompts.
func TestReportPromptAgreesWithSchema(t *testing.T) {
	s := schema(t, "report")
	const question = `{"text":"t","header":"h","options":[{"label":"a","description":"d"},{"label":"b"}],"multiSelect":false}`
	label := func(prompt string) string {
		return `{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":false,"asks":[],"prompt":` + prompt + `}`
	}
	questions := func(qs string) string { return label(`{"id":"toolu_1","questions":` + qs + `}`) }
	accepted := []string{
		questions(`[` + question + `]`),
		questions(`[` + question + `,` + question + `]`),
		questions(`[{"text":"t","header":"","options":[],"multiSelect":true}]`),
		`{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t"}],"prompt":{"id":"toolu_1","questions":[` + question + `]}}`,
	}
	refused := []string{
		questions(`[]`),
		questions(`null`),
		label(`{"id":"toolu_1","questions":[` + question + `],"extra":1}`),
		questions(`[{"text":"","header":"h","options":[{"label":"a"}],"multiSelect":false}]`),
		questions(`[{"header":"h","options":[{"label":"a"}],"multiSelect":false}]`),
		questions(`[{"text":"t","options":[{"label":"a"}],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":null,"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"},{"label":""}],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"},null],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"}]}]`),
		questions(`[{"text":"t","header":"h","options":["a"],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"description":"d"}],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a","description":null}],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a","preview":"p"}],"multiSelect":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"}],"multiSelect":false,"preview":false}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"}],"multiSelect":1}]`),
		questions(`[{"text":"t","header":"h","options":[{"label":"a"}],"multiSelect":false,"more":1}]`),
		label(`{"id":"toolu_1"}`),
		label(`{"questions":[` + question + `]}`),
		label(`{"id":"","questions":[` + question + `]}`),
		label(`{"id":"a:b","questions":[` + question + `]}`),
		label(`null`),
		label(`[]`),
		label(`"toolu_1"`),
	}
	for want, cases := range map[bool][]string{true: accepted, false: refused} {
		for _, c := range cases {
			_, err := ParseReport(c)
			if schemaOK := validate(t, s, []byte(c)) == nil; schemaOK != want || (err == nil) != want {
				t.Errorf("%s: schema accepts=%v, ParseReport err=%v, want accepted=%v", c, schemaOK, err, want)
			}
		}
	}
}

// A report must say whether its turn has ended, and an ask's id holds no `:`,
// which separates the parts of an item id.
func TestReportEndedAndID(t *testing.T) {
	s := schema(t, "report")
	if _, err := ParseReport(`{"version":8,"writer":"w","time":1766246400000,"turn":3,"asks":[]}`); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("no ended: err = %v, want one naming ended", err)
	}
	label := func(id string) string {
		return `{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"check","text":"t","id":` + id + `}]}`
	}
	l, err := ParseReport(label(`"pr-42"`))
	if err != nil || l.Asks[0].ID != "pr-42" {
		t.Errorf("id pr-42: ask = %+v, err = %v", l.Asks, err)
	}
	if err := validate(t, s, []byte(label(`"pr-42"`))); err != nil {
		t.Errorf("schema refuses id pr-42: %v", err)
	}
	for _, bad := range []string{`"a:b"`, `""`, `"a b"`, `null`, `42`} {
		if _, err := ParseReport(label(bad)); err == nil || !strings.Contains(err.Error(), "id") {
			t.Errorf("id %s: err = %v, want one naming id", bad, err)
		}
		if validate(t, s, []byte(label(bad))) == nil {
			t.Errorf("schema accepts id %s", bad)
		}
	}
}

// An ask's head is read when it is a commit SHA, and a report with any other
// head is refused.
func TestReportHead(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	label := func(head string) string {
		return `{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","head":` + head + `}]}`
	}
	l, err := ParseReport(label(`"` + sha + `"`))
	if err != nil || l.Asks[0].Head != sha {
		t.Errorf("head = %+v, %v, want %s", l.Asks, err, sha)
	}
	for _, bad := range []string{`"0123456789ABCDEF0123456789abcdef01234567"`, `"` + sha[:39] + `"`, `""`, `null`, `7`} {
		if _, err := ParseReport(label(bad)); err == nil {
			t.Errorf("head %s: accepted, want refused", bad)
		}
	}
}

// ParseReport and the schema accept the three merge methods and no other.
func TestReportMethod(t *testing.T) {
	s := schema(t, "report")
	for method, want := range map[string]string{
		`"squash"`: MethodSquash, `"merge"`: MethodMerge, `"rebase"`: MethodRebase,
		`"Squash"`: "", `"--squash"`: "", `""`: "", `null`: "", `7`: "",
	} {
		label := `{"version":8,"writer":"w","time":1766246400000,"turn":3,"ended":true,"asks":[{"kind":"merge","text":"t","subject":"https://github.com/o/r/pull/1","method":` + method + `}]}`
		l, err := ParseReport(label)
		if (err == nil) != (want != "") || err == nil && l.Asks[0].Method != want {
			t.Errorf("method %s: %+v, %v, want %q", method, l.Asks, err, want)
		}
		if err := validate(t, s, []byte(label)); (err == nil) != (want != "") {
			t.Errorf("method %s: schema says %v", method, err)
		}
	}
}

// ParseReport and the schema accept and refuse the same requests and opens: a
// request on an ended report with asks, and an open on a started one.
func TestReportRequestAndOpen(t *testing.T) {
	s := schema(t, "report")
	const (
		head  = `{"version":8,"writer":"w","time":1766246400000,"turn":9,`
		check = `{"kind":"check","text":"t"}`
	)
	cases := []struct {
		label string
		want  bool
	}{
		{head + `"ended":true,"asks":[` + check + `],"request":7}`, true},
		{head + `"ended":true,"asks":[` + check + `],"request":9}`, true},
		{head + `"ended":true,"asks":[` + check + `],"request":0}`, true},
		{head + `"ended":true,"asks":[],"request":7}`, false},
		{head + `"ended":false,"asks":[],"request":7}`, false},
		{head + `"ended":true,"asks":[` + check + `],"request":-1}`, false},
		{head + `"ended":true,"asks":[` + check + `],"request":7.5}`, false},
		{head + `"ended":true,"asks":[` + check + `],"request":null}`, false},
		{head + `"ended":true,"asks":[` + check + `],"request":9007199254740992}`, false},
		{head + `"ended":false,"asks":[],"open":{"request":7,"asks":[` + check + `]}}`, true},
		{head + `"ended":true,"asks":[],"open":{"request":7,"asks":[` + check + `]}}`, false},
		{head + `"ended":false,"asks":[],"open":{"request":7,"asks":[]}}`, false},
		{head + `"ended":false,"asks":[],"open":{"asks":[` + check + `]}}`, false},
		{head + `"ended":false,"asks":[],"open":{"request":7}}`, false},
		{head + `"ended":false,"asks":[],"open":{"request":7,"asks":[` + check + `],"more":1}}`, false},
		{head + `"ended":false,"asks":[],"open":{"request":7,"asks":[{"kind":"check","text":""}]}}`, false},
		{head + `"ended":false,"asks":[],"open":null}`, false},
	}
	for _, c := range cases {
		schemaOK := validate(t, s, []byte(c.label)) == nil
		_, err := ParseReport(c.label)
		if schemaOK != c.want || (err == nil) != c.want {
			t.Errorf("%s: schema accepts=%v, ParseReport err=%v, want accepted=%v", c.label, schemaOK, err, c.want)
		}
	}
	l, err := ParseReport(head + `"ended":false,"asks":[],"open":{"request":7,"asks":[` + check + `]}}`)
	if want := (&Open{Request: 7, Asks: []ReportAsk{{Kind: KindCheck, Text: "t"}}}); err != nil || !reflect.DeepEqual(l.Open, want) {
		t.Errorf("open = %+v, %v, want %+v", l.Open, err, want)
	}
	l, err = ParseReport(head + `"ended":true,"asks":[` + check + `],"request":7}`)
	if err != nil || l.RequestTurn() != 7 {
		t.Errorf("request = %d, %v, want 7", l.RequestTurn(), err)
	}
}
