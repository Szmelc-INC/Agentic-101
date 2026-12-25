package ui

import (
	"os"
	"strings"

	"github.com/muesli/termenv"
	"github.com/spf13/cobra"
)

// StyleHelp colors cobra's help/usage output per command.
func StyleHelp(root *cobra.Command) {
	paint := func(code string) func(string) string {
		return func(s string) string {
			if !ColorWanted() || hasFlag("--no-color") || termenv.NewOutput(os.Stdout).Profile == termenv.Ascii {
				return s
			}
			return "\x1b[" + code + "m" + s + "\x1b[0m"
		}
	}
	cobra.AddTemplateFunc("hdr", paint("1;38;2;31;138;138"))
	cobra.AddTemplateFunc("cmd", paint("38;2;192;192;192"))
	cobra.AddTemplateFunc("dim", paint("38;2;108;108;108"))
	root.SetUsageTemplate(`{{hdr "Usage:"}}{{if .Runnable}}
  {{cmd .UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{cmd .CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

{{hdr "Aliases:"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{hdr "Examples:"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{hdr "Commands:"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cmd (rpad .Name .NamePadding)}} {{dim .Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{hdr "Flags:"}}
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{hdr "Global Flags:"}}
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

{{dim (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}{{end}}
`)
}

func hasFlag(name string) bool {
	for _, a := range os.Args[1:] {
		if a == name || strings.HasPrefix(a, name+"=") {
			return true
		}
	}
	return false
}
