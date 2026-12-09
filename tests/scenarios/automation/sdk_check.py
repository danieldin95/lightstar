#!/usr/bin/env python3
"""Exercise the Python SDK against a live LightStar server.

Prints one line per check so ``tests/scenarios/automation/sdk.sh`` can turn the
results into suite PASS/FAIL/SKIP entries:

    PASS <label>
    SKIP <label>
    FAIL <label> <detail>

Run it by hand with:

    PYTHONPATH=python python3 tests/scenarios/automation/sdk_check.py \
        --url https://127.0.0.1:10010 --token "$LIGHTSTAR_TOKEN"
"""

import argparse
import sys


def parse_args(argv):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", required=True)
    parser.add_argument("--token")
    parser.add_argument("--user", default="admin")
    parser.add_argument("--password")
    parser.add_argument("--verify", action="store_true")
    parser.add_argument("--image", default="")
    parser.add_argument("--template", default="")
    parser.add_argument("--guest", default="")
    return parser.parse_args(argv)


def main(argv=None):
    args = parse_args(argv or sys.argv[1:])
    try:
        from lightstar import LightStar, LightStarError
    except Exception as exc:  # pragma: no cover - import guard for the suite
        print("FAIL sdk import %s" % exc)
        return 1

    client = LightStar(args.url, token=args.token, user=args.user,
                       password=args.password, verify=args.verify)

    def report(label, fn, skip_status=()):
        try:
            fn()
        except LightStarError as err:
            if err.status in skip_status:
                print("SKIP %s (not deployed: HTTP %s)" % (label, err.status))
            else:
                print("FAIL %s HTTP %s %s %s" % (label, err.status, err.code, err.message))
        except Exception as err:
            print("FAIL %s %s" % (label, err))
        else:
            print("PASS %s" % label)
        sys.stdout.flush()

    def health():
        doc = client.health()
        assert doc.get("status") == "ok", "status=%r" % doc.get("status")

    def v1_health():
        doc = client.v1_health()
        assert doc.get("user"), "user missing"

    def token_self():
        doc = client.token_self()
        assert doc.get("name"), "name missing"

    def image_listed():
        names = [item.get("name") for item in client.images().get("items", [])]
        assert args.image in names, "%s not listed" % args.image

    def template_listed():
        names = [item.get("name") for item in client.templates().get("items", [])]
        assert args.template in names, "%s not listed" % args.template

    def guest_listed():
        names = [item.get("name") for item in client.guests().get("items", [])]
        assert args.guest in names, "%s not listed" % args.guest

    def guest_status():
        doc = client.guest_status(args.guest)
        assert doc.get("state"), "state missing"

    def guest_ssh():
        doc = client.guest_ssh(args.guest)
        assert doc.get("command"), "command missing"

    def environments():
        assert "items" in client.environments()

    def tasks():
        assert "items" in client.tasks()

    def audit():
        doc = client.audit(limit=5)
        assert "items" in doc

    def missing_image():
        try:
            client.image("lt-sdk-missing")
        except LightStarError as err:
            assert err.status == 404 and err.code == "not_found", \
                "status=%s code=%s" % (err.status, err.code)
            return
        raise AssertionError("missing image did not raise")

    report("sdk health", health)
    report("sdk authenticated health", v1_health)
    report("sdk token self", token_self, skip_status=(404, 405))
    if args.image:
        report("sdk image list contains the fixture", image_listed)
    else:
        print("SKIP sdk image list (no image fixture)")
    if args.template:
        report("sdk template list contains the fixture", template_listed)
    else:
        print("SKIP sdk template list (no template fixture)")
    if args.guest:
        report("sdk guest list contains the fixture", guest_listed)
        report("sdk guest status", guest_status)
        report("sdk guest ssh bundle", guest_ssh)
    else:
        print("SKIP sdk guest checks (no guest fixture)")
    report("sdk environment list", environments)
    report("sdk task list", tasks)
    report("sdk audit query", audit)
    report("sdk error envelope mapping", missing_image)
    return 0


if __name__ == "__main__":
    sys.exit(main())
