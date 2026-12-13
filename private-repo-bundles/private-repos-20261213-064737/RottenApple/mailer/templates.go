package mailer

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// Templates are plain-text messages shared by the products. Data fields used: Product, Support, Code,
// Link, MinutesValid, Reason, Reference, AppealURL, Detail. Products can add or replace templates with Add.
type Templates struct {
	subj map[string]*template.Template
	body map[string]*template.Template
}

var builtins = map[string][2]string{
	"password_reset": {"Reset your {{.Product}} password",
		"Someone (hopefully you) asked to reset the password of your {{.Product}} account.\n\nYour code: {{.Code}}\nIt works once and expires in {{.MinutesValid}} minutes.\n\nIf this was not you, ignore this message; your password has not changed.\n\nQuestions: {{.Support}}\n"},
	"email_verify": {"Confirm your email for {{.Product}}",
		"Your confirmation code: {{.Code}}\nIt works once and expires in {{.MinutesValid}} minutes.\n\nQuestions: {{.Support}}\n"},
	"twofa_setup_link": {"Set up your authenticator app for {{.Product}}",
		"You asked to set up an authenticator app after signing in with your password.\n\nOpen this link to continue (it works once and expires in {{.MinutesValid}} minutes):\n{{.Link}}\n\nIf this was not you, do not open it: change your password and write to {{.Support}}.\n"},
	"moderation_notice": {"A notice about your {{.Product}} account ({{.Reference}})",
		"{{.Detail}}\n\nReason: {{.Reason}}\nReference: {{.Reference}}\n\nIf you think this is a mistake you can appeal: {{.AppealURL}}\nOr write to {{.Support}} and quote the reference.\n"},
	"appeal_update": {"Your appeal {{.Reference}} was updated",
		"{{.Detail}}\n\nReference: {{.Reference}}\nQuestions: {{.Support}}\n"},
	"test": {"{{.Product}} email test",
		"This is a single test message from the {{.Product}} mailer, sent to confirm that SMTP sign-in and TLS work.\n{{.Detail}}\n"},
}

// DefaultTemplates returns the built-in set.
func DefaultTemplates() *Templates {
	t := &Templates{subj: map[string]*template.Template{}, body: map[string]*template.Template{}}
	for k, v := range builtins {
		if err := t.Add(k, v[0], v[1]); err != nil {
			panic(err)
		}
	}
	return t
}

// Add registers (or replaces) a template.
func (t *Templates) Add(name, subject, body string) error {
	s, err := template.New(name + ".subject").Option("missingkey=error").Parse(subject)
	if err != nil {
		return err
	}
	b, err := template.New(name).Option("missingkey=error").Parse(body)
	if err != nil {
		return err
	}
	t.subj[name], t.body[name] = s, b
	return nil
}

// Render builds a Message for one recipient. Values containing CR/LF are refused in the subject.
func (t *Templates) Render(name, to string, data map[string]interface{}) (Message, error) {
	s, ok := t.subj[name]
	if !ok {
		return Message{}, fmt.Errorf("mailer: no template %q", name)
	}
	var sb, bb bytes.Buffer
	if err := s.Execute(&sb, data); err != nil {
		return Message{}, err
	}
	if err := t.body[name].Execute(&bb, data); err != nil {
		return Message{}, err
	}
	subj := sb.String()
	if strings.ContainsAny(subj, "\r\n") {
		return Message{}, ErrBadMessage
	}
	return Message{To: to, Subject: subj, Body: bb.String(), Template: name}, nil
}
