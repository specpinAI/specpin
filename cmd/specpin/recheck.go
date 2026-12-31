package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/gitx"
	"specpin.dev/specpin/internal/remote"
	"specpin.dev/specpin/internal/store"
)

// cmdRecheck clears "needs recheck" on the links to one rule. It shows the
// rule's wording next to each linked function, and the person confirms the
// link or removes it. Only a person clears it, and nothing is asked of the
// server.
func cmdRecheck(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("recheck", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "confirm every link to this rule without asking")
	unlink := fs.Bool("unlink", false, "remove every link to this rule instead")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("recheck takes one rule's ID, like FR-3")
	}
	if *yes && *unlink {
		return usageError("use --yes or --unlink, not both")
	}
	key := strings.ToUpper(pos[0])
	st, err := open()
	if err != nil {
		return err
	}
	if !st.Connected() {
		return exitWith(api.ExitUsage, "recheck is for rules pulled from the dashboard, and this repo isn't connected. Here, use specpin relink or specpin ack.")
	}
	c, err := remote.Load(st.Root)
	if err != nil {
		return err
	}
	links, err := remote.LoadLinks(st, c)
	if err != nil {
		return err
	}
	remote.Mark(links.All, c, nil)

	rule, exists := c.Rule(key)
	n := 0
	for _, l := range links.All {
		if l.RuleKey == key {
			n++
		}
	}
	switch {
	case n == 0:
		return exitWith(api.ExitOther, "Nothing here is linked to %s.", key)
	case !exists && !*unlink:
		return exitWith(api.ExitOther, "%s was retired, so there is nothing to compare its links with. Run specpin recheck %s --unlink to remove them.", key, key)
	case exists:
		fmt.Fprintf(out, "%s v%d: %s\n", key, rule.Version, rule.Text)
	}

	answers := bufio.NewReader(in)
	var keep []remote.Link
	confirmed, removed := 0, 0
	shown := rule.Version // the wording printed last
	for _, l := range links.All {
		if l.RuleKey != key {
			keep = append(keep, l)
			continue
		}
		ans := "n"
		switch {
		case *unlink:
			ans = "u"
		case *yes:
			ans = "y"
		case l.State == store.LinkCurrent:
			fmt.Fprintf(out, "  %s is up to date.\n", linkName(l.ID))
		default:
			if was, ok := c.PreviousText(key, l.RuleVersion); ok && l.RuleVersion != shown {
				fmt.Fprintf(out, "  was v%d: %s\n", l.RuleVersion, was)
				shown = l.RuleVersion
			}
			fmt.Fprintf(out, "  %s. Does it still match? [y]es / [u]nlink / [n]ot now: ", linkName(l.ID))
			line, err := answers.ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(out)
			}
			ans = strings.ToLower(strings.TrimSpace(line))
		}
		switch ans {
		case "y", "yes":
			if l.State != store.LinkCurrent {
				confirmed++
			}
			remote.Recheck(&l, rule)
			keep = append(keep, l)
		case "u", "unlink":
			removed++
		default:
			keep = append(keep, l)
		}
	}
	if confirmed+removed == 0 {
		fmt.Fprintln(out, "Nothing changed.")
		return nil
	}
	links.All = keep
	saved, err := links.Save(st, c)
	if err != nil {
		return err
	}
	if err := st.AppendDecision(store.Decision{
		At: now().UTC(), By: gitx.User(st.Root), Kind: "recheck", Doc: store.PulledDoc, Req: key,
		Note: fmt.Sprintf("%d confirmed, %d removed", confirmed, removed),
	}); err != nil {
		return err
	}
	if confirmed > 0 {
		fmt.Fprintf(out, "%s: %s confirmed against v%d.\n", key, count(confirmed, "link"), rule.Version)
	}
	if removed > 0 {
		fmt.Fprintf(out, "%s: %s removed.\n", key, count(removed, "link"))
	}
	printNotes(out, saved.Notes)
	return nil
}

// linkName is how a link reads in a sentence.
func linkName(symbol string) string {
	if symbol == "" {
		return "No code was linked"
	}
	return shortSymbolID(symbol)
}
