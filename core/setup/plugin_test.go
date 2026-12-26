package setup

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// openCodeFixture is a machine with OpenCode alone, and the folder its
// configuration is in.
func openCodeFixture(t *testing.T) (f *fixture, config string) {
	t.Helper()
	f = newFixture(t)
	f.tool("opencode")
	return f, filepath.Join(f.env.Home, ".config", "opencode")
}

// tree is every file under dir with its text.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func wantTree(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := tree(t, dir)
	for path, text := range want {
		if got[path] != text {
			t.Errorf("%s has %q, want %q", path, got[path], text)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s is new", path)
		}
	}
}

func TestOpenCodeGetsAPluginAndKeepsEverythingElse(t *testing.T) {
	f, config := openCodeFixture(t)
	f.write(filepath.Join(config, "opencode.jsonc"), "{\n  // mine\n}\n")
	f.write(filepath.Join(config, "cli.json"), `{"plugins": ["theirs"]}`)
	f.write(filepath.Join(config, "plugins", "theirs", "package.json"), `{"name": "theirs"}`)
	before := tree(t, config)

	asked := f.answers(true)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.err.String())
	}
	if len(*asked) != 1 {
		t.Errorf("asked %q", *asked)
	}
	plugin := filepath.Join(config, "plugins", "crook")
	want := map[string]string{}
	for path, text := range before {
		want[path] = text
	}
	for _, name := range []string{"package.json", "tui.js", "server.js", "answer.js", "follow.js", "hook.js"} {
		want[filepath.Join(plugin, name)] = f.read(filepath.Join("opencode", name))
	}
	wantTree(t, config, want)

	// A write would fail.
	os.Chmod(plugin, 0o555)
	t.Cleanup(func() { os.Chmod(plugin, 0o755) })
	if code := f.run(); code != 0 {
		t.Errorf("a second run: exit %d: %s", code, f.err.String())
	}
	os.Chmod(plugin, 0o755)

	f.runWith(false)
	wantTree(t, config, before)
	if exists(plugin) {
		t.Error("the plugin's folder is still there")
	}
}

func TestAnOlderPluginIsBroughtUpToDate(t *testing.T) {
	f, config := openCodeFixture(t)
	f.runWith(true)
	file := filepath.Join(config, "plugins", "crook", "tui.js")
	want := f.read(file)
	f.write(file, "// older")
	f.runWith(true)
	if got := f.read(file); got != want {
		t.Errorf("tui.js has %q", got)
	}
}

func TestAFolderThatIsNotCrooksPluginIsATODOAndIsKept(t *testing.T) {
	f, config := openCodeFixture(t)
	f.write(filepath.Join(config, "plugins", "crook", "package.json"), `{"name": "someone-elses"}`)
	before := tree(t, config)
	for _, install := range []bool{true, false} {
		f.opts.Hooks = &install
		if code := f.run(); code != 1 {
			t.Errorf("install %t: exit %d, want 1", install, code)
		}
		f.wantStderr(t, filepath.Join(config, "plugins", "crook"))
		wantTree(t, config, before)
	}
}

func TestTheOperatorsFileInThePluginsFolderStays(t *testing.T) {
	f, config := openCodeFixture(t)
	f.runWith(true)
	note := filepath.Join(config, "plugins", "crook", "note.txt")
	f.write(note, "mine")
	f.runWith(false)
	wantTree(t, config, map[string]string{note: "mine"})

	// What is left is no plugin, so neither run has anything against it.
	f.runWith(false)
	f.runWith(true)
	if !exists(filepath.Join(config, "plugins", "crook", "package.json")) || f.read(note) != "mine" {
		t.Error("the plugin was not installed beside the note")
	}
}

func TestThePluginGoesWhereOpenCodeLooks(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"XDG_CONFIG_HOME": dir}, filepath.Join(dir, "opencode")},
		{map[string]string{"XDG_CONFIG_HOME": dir, "OPENCODE_CONFIG_DIR": filepath.Join(dir, "own")}, filepath.Join(dir, "own")},
	} {
		f, _ := openCodeFixture(t)
		for k, v := range c.vars {
			f.vars[k] = v
		}
		f.runWith(true)
		if !exists(filepath.Join(c.want, "plugins", "crook", "tui.js")) {
			t.Errorf("%v: no plugin in %s", c.vars, c.want)
		}
	}
}
