package bootstrap

import "github.com/danieldin95/lightstar/dist/script"

// DefaultPostCreate runs when the caller leaves project.postCreate blank and
// the stage scripts exist either in the project's .star/auto directory or in
// the optional separate automation repository. It runs the stage scripts in
// order against the project checkout.
//
// Stage scripts are named <NN>-<stage>.sh with stage in prepare|build|case|post;
// missing prepare/build/post are skipped, a missing case is a configuration
// error, and a failing case is a business result (exit 0 + RESULT line).
//
// The scripts are plain project scripts: the runner only sets the working
// directory, bounds their runtime and captures their output. It does not inject
// platform variables or expect platform files from them.
var DefaultPostCreate = script.PostCreate
