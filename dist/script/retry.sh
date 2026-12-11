set +e
set -u
# Re-run the project setup that the bootstrap saved. The bootstrap writes
# /var/lib/lightstar-bootstrap/env with BOOT_USER and BOOT_REPO.
BASE=${BASE:-/var/lib/lightstar-bootstrap}
. "$BASE/env" 2>/dev/null || true
if [ -z "${BOOT_USER:-}" ] || [ -z "${BOOT_REPO:-}" ]; then
    echo "retry: missing $BASE/env (this guest was not bootstrapped by the platform)" >&2
    exit 2
fi
cd "$BOOT_REPO" 2>/dev/null || true
exec su - "$BOOT_USER" -c "cd \"$BOOT_REPO\" && bash \"$BASE/post-create.sh\""
