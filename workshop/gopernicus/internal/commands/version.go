package commands

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"
)

func buildVersion(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "0.0.0-dev"
	}
	return info.Main.Version
}

func runVersion(args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, "Usage: gopernicus version") }
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}

	fmt.Printf("gopernicus %s\n", buildVersion(debug.ReadBuildInfo()))
	fmt.Println(modulePath)
	return 0
}
