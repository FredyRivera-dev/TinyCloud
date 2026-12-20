package email

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// Email clients strip style sheets and block remote images, so every email is
// a table with inline styles and text only. The palette mirrors the app: near
// black background, bordered panels, muted labels, monospaced values and the
// purple brand accent.
const (
	emailBackground = "#000000"
	emailSurface    = "#000000"
	emailInset      = "#0a0a0a"
	emailBorder     = "#262626"
	emailDivider    = "#1f1f1f"
	emailText       = "#ededed"
	emailMuted      = "#a1a1a1"
	emailFaint      = "#666666"
	emailDanger     = "#f87171"
	emailFont       = "-apple-system,BlinkMacSystemFont,'Segoe UI',Helvetica,Arial,sans-serif"
	emailMono       = "ui-monospace,SFMono-Regular,Menlo,Consolas,monospace"
	repositoryURL   = "https://github.com/FredyRivera-dev/tinycloud"
)

type emailMeta struct {
	Label string
	Value string
}

func chip(label, color, background string) string {
	return `<span style="display:inline-block;padding:2px 7px;border-radius:4px;font-family:` + emailFont +
		`;font-size:10px;font-weight:600;line-height:1.7;color:` + color + `;background:` + background + `;">` +
		html.EscapeString(label) + `</span>`
}

func successChip(label string) string {
	return chip(label, "#34d399", "#10251c")
}

func dangerChip(label string) string {
	return chip(label, emailDanger, "#2a1414")
}

// panel matches the admin UI's Panel: a bordered surface with a header row and
// a status chip on the right.
func panel(title, chipHTML, contentHTML string) string {
	return `<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 28px;background:` + emailSurface + `;border:1px solid ` + emailBorder + `;border-radius:10px;">` +
		`<tr><td style="padding:11px 16px;border-bottom:1px solid ` + emailBorder + `;">` +
		`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0"><tr>` +
		`<td style="font-family:` + emailFont + `;font-size:12px;font-weight:600;color:` + emailText + `;">` + html.EscapeString(title) + `</td>` +
		`<td align="right">` + chipHTML + `</td>` +
		`</tr></table>` +
		`</td></tr>` +
		`<tr><td style="padding:14px 16px 18px;">` + contentHTML + `</td></tr>` +
		`</table>`
}

func metaTable(rows []emailMeta) string {
	var b strings.Builder
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 18px;">`)
	for _, row := range rows {
		if strings.TrimSpace(row.Value) == "" {
			continue
		}
		b.WriteString(`<tr>`)
		b.WriteString(`<td style="padding:9px 0;border-bottom:1px solid ` + emailDivider + `;font-family:` + emailFont + `;font-size:12px;color:` + emailFaint + `;">` + html.EscapeString(row.Label) + `</td>`)
		b.WriteString(`<td align="right" style="padding:9px 0;border-bottom:1px solid ` + emailDivider + `;font-family:` + emailMono + `;font-size:12px;color:` + emailText + `;">` + html.EscapeString(row.Value) + `</td>`)
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</table>`)
	return b.String()
}

func codeBlock(label, value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return `<div style="margin:0;">` +
		`<div style="margin:0 0 7px;font-family:` + emailFont + `;font-size:10px;font-weight:600;letter-spacing:0.08em;text-transform:uppercase;color:` + emailFaint + `;">` + html.EscapeString(label) + `</div>` +
		`<div style="padding:12px 14px;background:` + emailInset + `;border:1px solid ` + emailBorder + `;border-radius:8px;font-family:` + emailMono + `;font-size:12px;line-height:1.65;color:` + emailDanger + `;word-break:break-word;">` + html.EscapeString(value) + `</div>` +
		`</div>`
}

func ctaButton(label, url string) string {
	if url == "" {
		return ""
	}
	return `<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 40px;">` +
		`<tr><td style="border-radius:6px;background:` + emailText + `;">` +
		`<a href="` + html.EscapeString(url) + `" style="display:inline-block;padding:10px 20px;font-family:` + emailFont + `;font-size:14px;font-weight:600;line-height:1.2;color:` + emailBackground + `;text-decoration:none;border-radius:6px;">` + html.EscapeString(label) + `</a>` +
		`</td></tr></table>`
}

func footer() string {
	link := func(href, label string) string {
		return `<a href="` + href + `" style="color:` + emailMuted + `;text-decoration:none;">` + label + `</a>`
	}
	separator := `<span style="color:` + emailFaint + `;">&nbsp;&nbsp;·&nbsp;&nbsp;</span>`
	return `<p style="margin:0 0 14px;font-family:` + emailFont + `;font-size:12px;font-weight:600;color:` + emailText + `;">TinyCloud</p>` +
		`<p style="margin:0 0 16px;font-family:` + emailFont + `;font-size:12px;">` +
		link(repositoryURL, "GitHub") + separator +
		link(repositoryURL+"#readme", "Docs") + separator +
		link(repositoryURL+"/releases", "Releases") +
		`</p>` +
		`<p style="margin:0 0 10px;font-family:` + emailFont + `;font-size:12px;line-height:1.7;color:` + emailFaint + `;">You receive this because you own the project or requested the deployment.</p>` +
		`<p style="margin:0;font-family:` + emailFont + `;font-size:12px;line-height:1.7;color:` + emailFaint + `;">Copyright © ` + fmt.Sprintf("%d", time.Now().Year()) + ` TinyCloud. All rights reserved.</p>`
}

// renderEmail builds the shared dark shell used by every notification.
func renderEmail(preheader, heading, intro, bodyHTML, ctaLabel, ctaURL string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head>`)
	b.WriteString(`<meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">`)
	b.WriteString(`<meta name="color-scheme" content="dark">`)
	b.WriteString(`<meta name="supported-color-schemes" content="dark">`)
	b.WriteString(`<title>` + html.EscapeString(heading) + `</title>`)
	b.WriteString(`</head>`)
	b.WriteString(`<body style="margin:0;padding:0;background:` + emailBackground + `;color:` + emailText + `;">`)
	b.WriteString(`<div style="display:none;max-height:0;overflow:hidden;opacity:0;">` + html.EscapeString(preheader) + `</div>`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="` + emailBackground + `" style="background:` + emailBackground + `;">`)
	b.WriteString(`<tr><td align="center" style="padding:44px 20px 56px;">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:560px;">`)

	// Brand.
	b.WriteString(`<tr><td style="padding:0 0 36px;font-family:` + emailFont + `;font-size:15px;font-weight:600;letter-spacing:-0.01em;color:` + emailText + `;">`)
	b.WriteString(`<img src="cid:` + logoContentID + `" width="20" height="20" alt="" style="display:inline-block;vertical-align:middle;margin-right:9px;border:0;outline:none;text-decoration:none;">TinyCloud`)
	b.WriteString(`</td></tr>`)

	// Heading and intro.
	b.WriteString(`<tr><td style="padding:0 0 18px;font-family:` + emailFont + `;font-size:34px;line-height:1.12;font-weight:600;letter-spacing:-0.035em;color:` + emailText + `;">`)
	b.WriteString(html.EscapeString(heading))
	b.WriteString(`</td></tr>`)
	if intro != "" {
		b.WriteString(`<tr><td style="padding:0 0 32px;font-family:` + emailFont + `;font-size:15px;line-height:1.65;color:` + emailMuted + `;">`)
		b.WriteString(intro)
		b.WriteString(`</td></tr>`)
	}

	b.WriteString(`<tr><td>` + bodyHTML + ctaButton(ctaLabel, ctaURL) + `</td></tr>`)

	// Footer.
	b.WriteString(`<tr><td style="padding:36px 0 0;border-top:1px solid ` + emailBorder + `;">` + footer() + `</td></tr>`)
	b.WriteString(`</table></td></tr></table></body></html>`)
	return b.String()
}

// deploymentFailureEmail is the notification sent when a deployment fails.
func deploymentFailureEmail(failure FailedDeployment, link string) (string, string) {
	short := failure.CommitSHA
	if len(short) > 12 {
		short = short[:12]
	}
	errorText := strings.TrimSpace(failure.Error)
	if len(errorText) > 1500 {
		errorText = errorText[:1500] + "..."
	}

	content := metaTable([]emailMeta{
		{Label: "Project", Value: failure.ProjectName},
		{Label: "Commit", Value: short},
		{Label: "Branch", Value: failure.Branch},
		{Label: "Phase", Value: failure.Phase},
		{Label: "Finished", Value: failure.FinishedAt.UTC().Format("Jan 2, 2006 15:04 UTC")},
	}) + codeBlock("Error", errorText)

	intro := `The deployment of <strong style="color:` + emailText + `;font-weight:500;">` + html.EscapeString(failure.ProjectName) +
		`</strong> did not finish. The details are below.`
	htmlBody := renderEmail(
		"Deployment failed for "+failure.ProjectName,
		"Deployment failed",
		intro,
		panel("Deployment", dangerChip("failed"), content),
		"View deployment",
		link,
	)

	var text strings.Builder
	fmt.Fprintf(&text, "Deployment failed: %s\n\n", failure.ProjectName)
	fmt.Fprintf(&text, "Project: %s (%s)\n", failure.ProjectName, failure.ProjectSlug)
	fmt.Fprintf(&text, "Commit: %s on %s\n", short, failure.Branch)
	fmt.Fprintf(&text, "Phase: %s\n", failure.Phase)
	fmt.Fprintf(&text, "Finished: %s\n", failure.FinishedAt.UTC().Format(time.RFC3339))
	if errorText != "" {
		fmt.Fprintf(&text, "\nError:\n%s\n", errorText)
	}
	fmt.Fprintf(&text, "\nDeployment: %s\n", failure.ID)
	if link != "" {
		fmt.Fprintf(&text, "Review it: %s\n", link)
	}
	text.WriteString("\nYou receive this because you own the project or requested the deployment.\n")
	text.WriteString("TinyCloud · " + repositoryURL + "\n")
	return htmlBody, text.String()
}

// testEmail is the message sent by the admin test button.
func testEmail(link, from string) string {
	content := metaTable([]emailMeta{
		{Label: "Sender", Value: from},
		{Label: "Status", Value: "ready"},
	})
	return renderEmail(
		"Test email from TinyCloud",
		"Test email",
		`This is a test email from your TinyCloud instance. Email notifications are configured correctly.`,
		panel("Email settings", successChip("configured"), content),
		"Open TinyCloud",
		link,
	)
}
