package create

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// Prompter is the person's terminal: it shows a question and reads the answer, hidden for a password, and takes the
// reason an answer was refused.
type Prompter interface {
	io.Writer
	Line(question string) (string, error)
	Hidden(question string) (string, error)
}

// Ask fills in, at a terminal, what create asks a person for and o lacks: the name, the goal and, with --password and
// no --password-env, the password, which it returns. Each answer is checked as typed and asked again with the reason.
// Without a terminal nothing is asked, and Check says what is missing.
func Ask(o *Options, p Prompter, passwordEnv string) (password string, err error) {
	if p == nil {
		return "", nil
	}
	if o.Name == "" {
		if o.Name, err = again(p, func() (string, error) { return line(p, "Name (the handle @name, permanent): ") },
			CheckName); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(o.Goal) == "" {
		q := "Goal (one line, public and permanent): "
		if o.Password {
			q = "Goal (one line, permanent, and every member sees it): "
		}
		if o.Goal, err = again(p, func() (string, error) { return line(p, q) }, func(goal string) error {
			if goal == "" {
				return errors.New("Give one line on what the swarm is for.")
			}
			g := Options{Goal: goal, Password: o.Password}
			_, err := checkTexts(g)
			return err
		}); err != nil {
			return "", err
		}
	}
	if o.Password && passwordEnv == "" {
		return again(p, func() (string, error) {
			first, err := p.Hidden("Password joining will need: ")
			if err != nil || first == "" {
				return first, err
			}
			second, err := p.Hidden("Again: ")
			if err != nil {
				return "", err
			}
			if second != first {
				return "", errMismatch
			}
			return first, nil
		}, func(pw string) error {
			if pw == "" {
				return errors.New("The password can't be empty.")
			}
			return nil
		})
	}
	return "", nil
}

var errMismatch = errors.New("The two don't match.")

func line(p Prompter, question string) (string, error) {
	s, err := p.Line(question)
	return strings.TrimSpace(s), err
}

// again reads an answer until check takes it, saying why each one it refuses was refused.
func again(p Prompter, read func() (string, error), check func(string) error) (string, error) {
	for {
		v, err := read()
		if errors.Is(err, errMismatch) {
			fmt.Fprintln(p, err)
			continue
		}
		if err != nil {
			return "", fmt.Errorf("nothing was created: %w", err)
		}
		if err := check(v); err != nil {
			fmt.Fprintln(p, err)
			continue
		}
		return v, nil
	}
}
