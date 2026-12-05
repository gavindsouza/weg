package iostreams

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/gavindsouza/weg/internal/errs"
)

const maxConfirmAttempts = 3

// refuse is the error returned when a prompt is needed but no terminal is
// available. flag names the option that answers the question without one.
func refuse(question, flag string) error {
	return errs.Refused(errs.CodeNeedsConfirmation,
		fmt.Sprintf("%s; pass --%s", question, strings.TrimPrefix(flag, "--")))
}

func (s *IOStreams) reader() *bufio.Reader {
	if s.br == nil {
		s.br = bufio.NewReader(s.In)
	}
	return s.br
}

// readLine reads one line from In, without its line ending. Input that ends
// before a newline is returned as a line if it has any text.
func (s *IOStreams) readLine() (string, error) {
	line, err := s.reader().ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", fmt.Errorf("read answer: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// ask writes the question to ErrOut and reads the answer.
func (s *IOStreams) ask(question string) (string, error) {
	if _, err := fmt.Fprint(s.ErrOut, question); err != nil {
		return "", fmt.Errorf("write prompt: %w", err)
	}
	return s.readLine()
}

// Confirm asks a yes or no question. Off a terminal it refuses, naming the
// flag that answers it.
func (s *IOStreams) Confirm(question string, def bool, flag string) (bool, error) {
	if !s.CanPrompt() {
		return false, refuse(question, flag)
	}
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	for range maxConfirmAttempts {
		answer, err := s.ask(fmt.Sprintf("%s %s ", question, hint))
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
	return false, errs.Usage(errs.CodeUsage, "no valid answer: expected yes or no")
}

// Input asks for a line of text, returning def for an empty answer.
func (s *IOStreams) Input(question, def, flag string) (string, error) {
	if !s.CanPrompt() {
		return "", refuse(question, flag)
	}
	text := question + " "
	if def != "" {
		text = fmt.Sprintf("%s (%s) ", question, def)
	}
	answer, err := s.ask(text)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(answer) == "" {
		return def, nil
	}
	return strings.TrimSpace(answer), nil
}

// Password asks for a secret without echoing it when In is a terminal.
func (s *IOStreams) Password(question, flag string) (string, error) {
	if !s.CanPrompt() {
		return "", refuse(question, flag)
	}
	if f, ok := s.In.(*os.File); ok {
		if _, err := fmt.Fprint(s.ErrOut, question+" "); err != nil {
			return "", fmt.Errorf("write prompt: %w", err)
		}
		b, err := term.ReadPassword(int(f.Fd()))
		_, _ = fmt.Fprintln(s.ErrOut)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		return string(b), nil
	}
	return s.ask(question + " ")
}
