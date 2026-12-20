package email

import (
	_ "embed"
	"encoding/base64"
)

// The app logo is embedded so every email carries it without a remote image
// host. SVG is not rendered by most mail clients, so it is a PNG delivered as
// an inline CID attachment.
//
//go:embed assets/logo.png
var logoPNG []byte

const logoContentID = "tinycloud-logo"

func logoAttachment() Attachment {
	return Attachment{
		Filename:  "tinycloud.png",
		Content:   base64.StdEncoding.EncodeToString(logoPNG),
		ContentID: logoContentID,
	}
}
