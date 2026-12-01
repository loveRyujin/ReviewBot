package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/erikgeiser/promptkit/confirmation"
	"golang.org/x/term"
)

// errNoAnswer means stdin is not a terminal and gave no answer.
var errNoAnswer = errors.New("no answer: stdin is not a terminal and is empty")

// confirm asks a yes/no question. In a terminal it shows the interactive
// prompt. Otherwise (input piped from a script or CI) it reads one line
// from stdin, since the interactive prompt cannot run without a console
// (it fails on Windows).
func confirm(question string, defaultYes bool) (bool, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		def := confirmation.No
		if defaultYes {
			def = confirmation.Yes
		}
		return confirmation.New(question, def).RunPrompt()
	}
	return confirmFrom(os.Stdin, os.Stdout, question, defaultYes)
}

// confirmFrom reads the answer to question from r: y/yes or n/no, any case;
// an empty line takes the default. Empty input is an error rather than the
// default, so a script that gives no answer never confirms by accident.
func confirmFrom(r io.Reader, w io.Writer, question string, defaultYes bool) (bool, error) {
	hint := "[y/N]"
	if defaultYes {
		hint = "[Y/n]"
	}
	_, _ = fmt.Fprintf(w, "%s %s ", question, hint)
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if errors.Is(err, io.EOF) && line == "" {
		_, _ = fmt.Fprintln(w)
		return false, errNoAnswer
	}
	_, _ = fmt.Fprintln(w)
	switch answer := strings.ToLower(strings.TrimSpace(line)); answer {
	case "":
		return defaultYes, nil
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	default:
		return false, fmt.Errorf("unrecognized answer %q: answer y or n", answer)
	}
}
