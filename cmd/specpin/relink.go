package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"specpin.dev/specpin/internal/agent"
	"specpin.dev/specpin/internal/link"
)

// cmdRelink relinks a single requirement, used when `specpin verify`
// shows it as missing or stale: re-running the full link prompt for
// every requirement would otherwise ask the agent about things that
// did not change. Every other requirement's existing link carries
// over untouched.
func cmdRelink(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("relink", flag.ContinueOnError)
	printPrompt := fs.Bool("print-prompt", false, "print the prompt instead of running the agent")
	stats := fs.Bool("stats", false, "print the batch's requirement count, character count and omissions, instead of running the agent")
	from := fs.String("from", "", "read the agent's reply from this file (- for stdin)")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the agent")
	allowSecrets := fs.Bool("allow-secrets", false, "send the prompt even if it looks like it contains a secret")
	commitFlag := fs.String("commit", "", "pin the proposed link set to this commit instead of HEAD")
	pickCommitFlag := fs.Bool("pick-commit", false, "show recent commits and choose one instead of using HEAD")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	pos = withPulledDoc(pos, 2)
	if len(pos) != 2 {
		return usageError("relink takes a doc name and a requirement ID")
	}
	slug, reqID := pos[0], pos[1]
	st, err := open()
	if err != nil {
		return err
	}
	opts := link.Options{OnlyReqs: []string{reqID}}

	if *stats {
		return printLinkStats(out, st, slug, opts)
	}

	// Code from the repo goes into this prompt, same as `link`, so it
	// gets the same secret scan before it is ever sent or printed.
	if *from == "" {
		promptText, err := link.PromptFor(st, slug, opts)
		if err != nil {
			return err
		}
		if !*allowSecrets {
			if found := link.ScanSecrets(promptText); len(found) > 0 {
				fmt.Fprintln(out, "This looks like it has a secret in it, so nothing was sent:")
				for _, s := range found {
					fmt.Fprintf(out, "  line %d: %s\n", s.Line, s.Kind)
				}
				fmt.Fprintln(out, "\nIf this is a false alarm, run again with --allow-secrets.")
				return errors.New("possible secret in the prompt")
			}
		}
		if *printPrompt {
			fmt.Fprint(out, promptText)
			return nil
		}
	}

	commit, err := pickCommit(st.Root, *commitFlag, *pickCommitFlag, os.Stdin, out)
	if err != nil {
		return err
	}

	var res *link.Result
	if *from != "" {
		var data []byte
		if *from == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(*from)
		}
		if err != nil {
			return err
		}
		res, err = link.Accept(st, slug, string(data), "you", commit, opts, now())
		return reportLink(out, slug, "The reply", res, err)
	}

	cfg, err := st.Config()
	if err != nil {
		return err
	}
	who := displayName(cfg.Agent.Name)
	fmt.Fprintf(errOut, "Asking %s to relink %s %s. This usually takes under a minute.\n", who, slug, reqID)
	res, err = link.Link(st, slug, func(prompt string) (string, error) {
		return agent.Run(context.Background(), cfg.Agent.Command, prompt, *timeout)
	}, cfg.Agent.Name, commit, opts, now())
	return reportLink(out, slug, who, res, err)
}
