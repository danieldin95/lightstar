#!/usr/bin/env python3
"""Read-only tour of the LightStar Python SDK.

Set the server and a token, then run it:

    export LIGHTSTAR_URL=https://127.0.0.1:10010
    export LIGHTSTAR_TOKEN=lst_...
    PYTHONPATH=python python3 python/examples/readonly.py

It never creates or deletes anything, so it is safe against a shared server.
"""

import os
import sys

from lightstar import LightStar, LightStarError


def main():
    url = os.environ.get("LIGHTSTAR_URL", "https://127.0.0.1:10010")
    token = os.environ.get("LIGHTSTAR_TOKEN")
    user = os.environ.get("LIGHTSTAR_USER")
    password = os.environ.get("LIGHTSTAR_PASSWORD")
    if not token and not user:
        print("set LIGHTSTAR_TOKEN or LIGHTSTAR_USER/LIGHTSTAR_PASSWORD", file=sys.stderr)
        return 2
    client = LightStar(url, token=token, user=user, password=password,
                       verify=os.environ.get("LIGHTSTAR_VERIFY") == "1")

    health = client.health()
    print("server    %s %s" % (health.get("version"), health.get("commit", "")))
    try:
        me = client.token_self()
        print("token     %s scopes=%s" % (me.get("name"), ",".join(me.get("scopes") or [])))
    except LightStarError as err:
        print("token     (self endpoint unavailable: HTTP %s)" % err.status)
    print("user      %s" % client.v1_health().get("user"))

    for label, call in (
        ("images", lambda: client.images().get("items", [])),
        ("templates", lambda: client.templates().get("items", [])),
        ("guests", lambda: client.guests().get("items", [])),
        ("environments", lambda: client.environments().get("items", [])),
        ("tasks", lambda: client.tasks().get("items", [])),
    ):
        try:
            items = call()
        except LightStarError as err:
            print("%-11s error HTTP %s %s" % (label, err.status, err.code))
            continue
        names = [item.get("name") or item.get("id") for item in items[:5]]
        print("%-11s %d %s" % (label, len(items), names))

    try:
        events = client.audit(limit=3).get("items", [])
        print("audit     %d recent: %s" % (len(events),
                                          [item.get("action") for item in events]))
    except LightStarError as err:
        print("audit     error HTTP %s %s" % (err.status, err.code))
    return 0


if __name__ == "__main__":
    sys.exit(main())
