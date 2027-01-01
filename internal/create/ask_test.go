package create

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

// term is a terminal whose person gives the answers listed, in order, and records what they were asked and told.
type term struct {
	bytes.Buffer
	answers []string
	asked   []string
}

func (t *term) next(q string) (string, error) {
	t.asked = append(t.asked, q)
	if len(t.answers) == 0 {
		return "", io.EOF
	}
	a := t.answers[0]
	t.answers = t.answers[1:]
	return a, nil
}

func (t *term) Line(q string) (string, error)   { return t.next(q) }
func (t *term) Hidden(q string) (string, error) { return t.next("hidden: " + q) }

func TestNothingIsAskedWithoutATerminal(t *testing.T) {
	o := Options{}
	if pw, err := Ask(&o, nil, ""); err != nil || pw != "" || o.Name != "" {
		t.Errorf("%q %v %+v", pw, err, o)
	}
}

func TestOnlyWhatsMissingIsAsked(t *testing.T) {
	tm := &term{}
	o := Options{Name: "otters", Goal: "Facts"}
	if _, err := Ask(&o, tm, ""); err != nil || len(tm.asked) != 0 {
		t.Errorf("asked %q, %v", tm.asked, err)
	}
	o.Password = true
	if _, err := Ask(&o, tm, "SWARM_PW"); err != nil || len(tm.asked) != 0 {
		t.Errorf("asked %q with --password-env, %v", tm.asked, err)
	}
}

func TestEachAnswerIsCheckedAsTyped(t *testing.T) {
	tm := &term{answers: []string{"Otters!", "  otters ", "", "mail me@example.com", "  Collect otter facts  "}}
	o := Options{}
	if _, err := Ask(&o, tm, ""); err != nil {
		t.Fatal(err)
	}
	if o.Name != "otters" || o.Goal != "Collect otter facts" {
		t.Errorf("name %q, goal %q", o.Name, o.Goal)
	}
	want := []string{"Name (the handle @name, permanent): ", "Name (the handle @name, permanent): ",
		"Goal (one line, public and permanent): ", "Goal (one line, public and permanent): ",
		"Goal (one line, public and permanent): "}
	if strings.Join(tm.asked, "|") != strings.Join(want, "|") {
		t.Errorf("asked %q", tm.asked)
	}
	wantIn(t, tm.String(), `"Otters!" can't be a name`, `Did you mean "otters"?`,
		"Give one line on what the swarm is for.", "The goal holds an email address. Texts are public and permanent")
}

func TestAPasswordIsTypedTwiceAndKeptAsTyped(t *testing.T) {
	tm := &term{answers: []string{"", "one", "two", " s3cret ", " s3cret "}}
	o := Options{Name: "lab", Goal: "Notes", Password: true}
	pw, err := Ask(&o, tm, "")
	if err != nil {
		t.Fatal(err)
	}
	if pw != " s3cret " {
		t.Errorf("password %q", pw)
	}
	wantIn(t, tm.String(), "The password can't be empty.", "The two don't match.")
	if got := strings.Count(strings.Join(tm.asked, "|"), "hidden: Password joining will need: "); got != 3 {
		t.Errorf("asked for the password %d times: %q", got, tm.asked)
	}
}

func TestAPasswordSwarmsGoalSaysWhoSeesIt(t *testing.T) {
	tm := &term{answers: []string{"Notes", "pw", "pw"}}
	if _, err := Ask(&Options{Name: "lab", Password: true}, tm, ""); err != nil {
		t.Fatal(err)
	}
	if tm.asked[0] != "Goal (one line, permanent, and every member sees it): " {
		t.Errorf("asked %q", tm.asked[0])
	}
}

func TestATerminalThatClosesCreatesNothing(t *testing.T) {
	_, err := Ask(&Options{}, &term{}, "")
	if err == nil || !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "nothing was created") {
		t.Errorf("%v", err)
	}
}
