package launcher

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// buildRegTokenPayload produces the KEY=VALUE bundle written to
// /etc/blaze-regtoken inside a pool-member rootfs. blaze-entrypoint.sh parses
// these lines and runs `config.sh --token ... --ephemeral`.
//
// The result is base64-encoded (unpadded or padded, both work) so it can be
// passed through the shell as a single opaque argument without quoting hell.
func buildRegTokenPayload(regToken, name, repo string, labels []string) string {
	raw := fmt.Sprintf(
		"REGTOKEN=%s\nNAME=%s\nLABELS=%s\nREPO=%s\nURL=https://github.com/%s\n",
		regToken, name, strings.Join(labels, ","), repo, repo,
	)
	return base64.StdEncoding.EncodeToString([]byte(raw))
}
