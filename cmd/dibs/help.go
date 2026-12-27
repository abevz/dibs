package main

import (
	"fmt"
	"sort"
	"strings"
)

func isHelpArg(arg string) bool {
	return arg == "--help" || arg == "-help" || arg == "-h" || arg == "help"
}

func immediateSubcommands(group string) []string {
	prefix := commandPath(group, "")
	var names []string
	for key := range catalog {
		if name, ok := strings.CutPrefix(key, prefix); ok && !strings.Contains(name, " ") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// rootHelp and groupHelp share the same route-derived tree and descriptions.
func rootHelp() string {
	var b strings.Builder
	b.WriteString("Commands:\n")
	var appendGroup func(string, int)
	appendGroup = func(group string, depth int) {
		for _, name := range immediateSubcommands(group) {
			key := commandPath(group, name)
			fmt.Fprintf(&b, "%s%-20s %s\n", strings.Repeat("  ", depth), name, catalog[key].description)
			if len(immediateSubcommands(key)) > 0 {
				appendGroup(key, depth+1)
			}
		}
	}
	appendGroup("", 1)
	b.WriteString("\nRun dibs <command> --help for details.\n")
	return b.String()
}

// groupHelp renders namespaces before leaf validation.
func groupHelp(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	path := args
	if isHelpArg(args[len(args)-1]) {
		path = args[:len(args)-1]
	}
	if len(path) == 0 {
		return "", false
	}
	group := strings.Join(path, " ")
	names := immediateSubcommands(group)
	if len(names) == 0 {
		return "", false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: dibs %s <subcommand>\n\nSubcommands:\n", group)
	for _, name := range names {
		fmt.Fprintf(&b, "  %-20s %s\n", name, catalog[commandPath(group, name)].description)
	}
	fmt.Fprintf(&b, "\nRun dibs %s <subcommand> --help for flags.\n", group)
	return b.String(), true
}

func (app *App) printGroupHelp(args []string) bool {
	if help, ok := groupHelp(args); ok {
		fmt.Fprint(app.stdout, help)
		return true
	}
	return false
}

func leafHelp(args []string) (string, bool) {
	route := matchCommand(args)
	if route.run == nil {
		return "", false
	}

	var b, details strings.Builder
	fmt.Fprintf(&b, "Usage: dibs %s", route.key)
	var required []string
	if arg := route.argument.value; arg != "" {
		fmt.Fprintf(&b, " %s", arg)
		required = append(required, arg)
	}
	for _, flag := range route.flags {
		if flag.name == "--lease-token" {
			continue // Never suggest a secret as an argv value.
		}
		label := flag.name
		if flag.value != "" {
			label += " <" + flag.value + ">"
		}
		requirement := "Optional"
		if flag.required && flag.name != "--lease-generation" {
			requirement = "Required"
			required = append(required, flag.name)
			fmt.Fprintf(&b, " %s", label)
		} else {
			fmt.Fprintf(&b, " [%s]", label)
		}
		fmt.Fprintf(&details, "  %-42s %s. %s\n", label, requirement, flag.description)
	}
	fmt.Fprintf(&b, "%s\n\n%s\n", route.synopsis, route.description)
	if len(required) > 0 {
		b.WriteString("\nRequired: " + strings.Join(required, ", ") + "\n")
	}
	if arg := route.argument; arg.value != "" {
		fmt.Fprintf(&b, "\nArgument:\n  %s  %s\n", arg.value, arg.description)
	}
	if details.Len() > 0 {
		b.WriteString("\nFlags:\n")
		b.WriteString(details.String())
	}
	b.WriteString(route.notes)
	if route.needsLease() {
		b.WriteString("Lease token: use DIBS_LEASE_TOKEN or DIBS_LEASE_TOKEN_FILE; never put a token in argv. Prefer dibs issue run.\n")
		b.WriteString(lifecycleHint + "\n")
	}
	return b.String(), true
}

func (app *App) printLocalHelp(args []string) bool {
	if !hasHelpFlag(args) {
		return false
	}
	if help, ok := leafHelp(args); ok {
		fmt.Fprint(app.stdout, help)
		return true
	}
	return false
}
