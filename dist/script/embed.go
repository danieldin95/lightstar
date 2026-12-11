// Package script ships the shell helpers LightStar runs inside guests.
package script

import _ "embed"

// PostCreate is the default project setup runner. It is kept as a shell
// script so the automation can be reviewed and changed without editing Go.
//
//go:embed post-create.sh
var PostCreate string

// Retry re-runs the saved project setup through the guest agent.
//
//go:embed retry.sh
var Retry string
