// lif begins an application written in Hago with Líf.
//
//	lif new DIR [-replace PATH]     an application in DIR, which has to be new or empty
//	lif guide                       the guide, of the version that is run
//
// In the application, go run github.com/Ragnagrok/lif/cmd/lif guide is that of the version it uses.
// -replace takes Líf from a directory, to work on Líf itself.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/Ragnagrok/lif"
)

const itself = "github.com/Ragnagrok/lif"

const usage = `usage: lif new DIR [-replace PATH]    begin an application in DIR
       lif guide                      how programs are written with Líf`

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "guide":
		fmt.Print(lif.Guide)
	case len(args) == 2 && args[0] == "new":
		check(begin(args[1], ""))
	case len(args) == 4 && args[0] == "new" && args[2] == "-replace":
		check(begin(args[1], args[3]))
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "lif:", err)
		os.Exit(1)
	}
}

func free(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s is there already", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func begin(dir, replace string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if replace != "" {
		if replace, err = filepath.Abs(replace); err != nil {
			return err
		}
	}
	files, err := fs.Sub(lif.Template, "template")
	if err != nil {
		return err
	}
	// what is there already stays, and nothing of it is written over
	if err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return free(filepath.Join(dir, name))
	}); err != nil {
		return err
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if err := free(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if err := os.CopyFS(dir, files); err != nil {
		return err
	}
	run := func(args ...string) error {
		c := exec.Command("go", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, out)
		}
		return nil
	}
	if err := run("mod", "init", "example.com/"+filepath.Base(dir)); err != nil {
		return err
	}
	if replace != "" {
		err = run("mod", "edit", "-require", itself+"@v0.0.0", "-replace", itself+"="+replace)
	} else {
		err = run("get", itself+"@"+version())
	}
	if err != nil {
		return err
	}
	if err := run("mod", "tidy"); err != nil {
		return err
	}
	fmt.Printf("%s is an application of notes, to change into yours: README.md says its commands\n", dir)
	return nil
}

// The version that is run, if it was taken as go run ...@latest does.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == itself && strings.HasPrefix(info.Main.Version, "v") && !strings.Contains(info.Main.Version, "+dirty") {
		return info.Main.Version
	}
	return "latest"
}
