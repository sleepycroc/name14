# shellcheck shell=bash
# Source this from bash or zsh: it prepares an isolated run and exports its variables.
# setup.sh does the work in its own strict shell, so the options of the calling shell stay as they are.
if qa_exports=$("$(dirname "${BASH_SOURCE[0]:-$0}")/setup.sh"); then
	eval "$qa_exports"
	unset qa_exports
else
	unset qa_exports
	return 1
fi
