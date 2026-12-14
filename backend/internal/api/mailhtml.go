package api

import (
	"bytes"
	"html/template"
)

// mailTemplate is the branded HTML body for account emails. Tables and inline
// styles because email clients ignore most CSS; the logo is a PNG because many
// clients block SVG. The plain-text body is always sent alongside it.
var mailTemplate = template.Must(template.New("mail").Parse(`<!doctype html>
<html><body style="margin:0;background:#f4f1ec">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f1ec;padding:32px 12px;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif">
<tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:480px;background:#ffffff;border:1px solid #e6e0d6;border-radius:14px">
<tr><td style="padding:28px 32px 0">
<img src="{{.Origin}}/apple-touch-icon.png" width="36" height="36" alt="" style="vertical-align:middle;border-radius:9px">
<span style="vertical-align:middle;margin-left:10px;font-size:17px;font-weight:600;color:#1c1915">Crossread</span>
</td></tr>
<tr><td style="padding:24px 32px 0">
<h1 style="margin:0 0 10px;font-size:20px;line-height:1.3;color:#1c1915">{{.Heading}}</h1>
<p style="margin:0;font-size:15px;line-height:1.55;color:#4a443c">{{.Intro}}</p>
</td></tr>
<tr><td style="padding:24px 32px">
<a href="{{.Link}}" style="display:inline-block;background:#c4560f;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:12px 24px;border-radius:9px">{{.Button}}</a>
</td></tr>
<tr><td style="padding:0 32px 28px;font-size:13px;line-height:1.55;color:#7a7268">
<p style="margin:0 0 12px">{{.Note}}</p>
<p style="margin:0">Button not working? Paste this link into your browser:<br><a href="{{.Link}}" style="color:#7a7268;word-break:break-all">{{.Link}}</a></p>
</td></tr>
</table>
</td></tr>
</table>
</body></html>`))

type mailContent struct {
	Origin, Heading, Intro, Button, Link, Note string
}

// renderMail returns the HTML body; html/template escapes every field.
func renderMail(c mailContent) string {
	var b bytes.Buffer
	if err := mailTemplate.Execute(&b, c); err != nil {
		return "" // the plain-text body still goes out
	}
	return b.String()
}
