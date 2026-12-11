package bootstrap

import "github.com/danieldin95/lightstar/dist/script"

// DefaultPostCreate runs when the project has a .star/auto directory and the
// caller leaves project.postCreate blank. It runs the project's stage scripts
// in order.
//
// Stage scripts are named <NN>-<stage>.sh with stage in prepare|build|case|post;
// missing prepare/build/post are skipped, a missing case is a configuration
// error, and a failing case is a business result (exit 0 + RESULT line).
//
// The scripts are plain project scripts: the runner only sets the working
// directory, bounds their runtime and captures their output. It does not inject
// platform variables or expect platform files from them.
var DefaultPostCreate = script.PostCreate
