"""Run a PolarStar managed environment or resume observing one. Python 3.8+."""

import argparse
import json
import os
from pathlib import Path
import re
import secrets
import sys
import time
from urllib.parse import quote, urlsplit


# The ZIP carries the SDK beside this script. In the checkout use its source.
HERE = Path(__file__).resolve().parent
SDK = HERE if (HERE / "lightstar").is_dir() else HERE.parents[3] / "python"
if not (SDK / "lightstar" / "client.py").is_file():
    sys.exit("缺少 SDK，请使用完整的 polarstar-env.zip")
sys.path.insert(0, str(SDK))

from lightstar import LightStar, LightStarError, LightStarTimeout


CLUSTER = "/api/v1/cluster/"


def emit(**fields):
    output = json.dumps(fields, ensure_ascii=False)
    token = os.environ.get("LIGHTSTAR_TOKEN", "").strip()
    print(output.replace(token, "[redacted]") if token else output, flush=True)


def client():
    url = os.environ.get("POLARSTAR_URL", "").strip().rstrip("/")
    parts = urlsplit(url)
    if (parts.scheme != "https" or not parts.hostname or parts.username is not None
            or parts.query or parts.fragment or parts.path.endswith("/api/v1")):
        raise ValueError("POLARSTAR_URL 请使用可信的 HTTPS 管理面根地址，去掉页面路径和 /api/v1")
    token = os.environ.get("LIGHTSTAR_TOKEN", "").strip()
    if not token:
        raise ValueError("请通过环境变量 LIGHTSTAR_TOKEN 注入 PolarStar token")
    return LightStar(url, token=token, verify=True)


def check(polar):
    identity = polar.token_self()
    if not isinstance(identity, dict) or "scopes" not in identity:
        raise ValueError("token/self 未返回权限，请核对 PolarStar 根地址")
    scopes = set(identity["scopes"])
    write = bool(scopes.intersection({"env:rw", "cluster:rw", "admin"}))
    emit(user=identity.get("user"), scopes=sorted(scopes), expires=identity.get("expires"),
         canSubmit=write)
    if scopes.intersection({"catalog:r", "cluster:r", "cluster:rw", "admin"}):
        for resource in ("templates", "images", "secrets"):
            offset = 0
            while True:
                path = CLUSTER + resource + "?fresh=true&limit=1000&offset=" + str(offset)
                page = polar.request("GET", path)
                meta = page["metadata"]
                items = [{k: item[k] for k in ("node", "name", "type", "arch") if k in item}
                         for item in page["items"]]
                emit(resource=resource, items=items, partial=meta["partial"], stale=meta["stale"])
                offset += len(items)
                if not items or offset >= meta["total"]:
                    break
    if not write:
        raise ValueError("缺少环境写权限，建议使用 PolarStar 的 env-automation 组")


def read_spec(path):
    spec = json.loads(Path(path).read_text(encoding="utf-8"))
    if not isinstance(spec, dict) or not isinstance(spec.get("project"), dict):
        raise ValueError("需要包含 project 的 ENV JSON")
    if spec.get("template") and spec.get("image"):
        raise ValueError("不能同时使用 template 和 image")
    if not (spec.get("template") or spec.get("image") or spec.get("members")):
        raise ValueError("请选择一个 template 或 image")
    project = spec["project"]
    repos = [project]
    if project.get("auto") is not None:
        repos.append(project["auto"])
    for repo in repos:
        raw = repo.get("url") if isinstance(repo, dict) else None
        if not isinstance(raw, str) or not raw.strip():
            raise ValueError("项目和自动化仓库都需要有效的 url")
        url = urlsplit(raw.strip())
        if url.hostname == "git.example.com" or raw.strip().startswith("git@git.example.com:"):
            raise ValueError("请填写实际仓库 URL，示例地址不能提交")
        if url.password or (url.scheme in ("http", "https") and url.username):
            raise ValueError("Git URL 不应带凭据，私有仓库请使用 SSH URL 和 auth.secretRef")
        auth = repo.get("auth")
        if auth and (not isinstance(auth, dict) or auth.get("type") != "ssh_deploy_key"
                     or not auth.get("secretRef")):
            raise ValueError("私有仓库需要 auth.type=ssh_deploy_key 和 auth.secretRef")
    spec.setdefault("name", "ci-" + secrets.token_hex(6))
    return spec


def wait_task(polar, name, task_id, deadline):
    if not task_id.startswith("ct-"):
        raise ValueError("未收到 PolarStar ct- 任务 ID")
    path = CLUSTER + "tasks/" + quote(task_id, safe="")
    while time.monotonic() < deadline:
        task = polar.request("GET", path)
        if task.get("target", name) != name:
            raise ValueError("任务与目标环境不匹配")
        if task["state"] == "done":
            return True
        if task["state"] not in ("pending", "running"):
            emit(name=name, taskId=task_id, task=task["state"],
                 code=task.get("errorCode"), error=task.get("error"))
            return False
        time.sleep(min(3, max(0, deadline - time.monotonic())))
    raise LightStarTimeout("等待建机超时")


def verdict(payload, job):
    status = payload["bootstrap"]
    if status["state"] == "failed" or status.get("exitCode", 0) != 0:
        return "bootstrap_failed", None
    if status["state"] != "done" or status.get("stage") != "post-create":
        return "unconfirmed", None
    pattern = r"(?m)^[ \t]*" + re.escape(job) + r"_RESULT rc=([0-9]+)[ \t\r]*$"
    matches = re.findall(pattern, payload["log"])
    if len(matches) != 1:
        return "unconfirmed", None
    rc = int(matches[0])
    return ("passed" if rc == 0 else "case_failed"), rc


def follow(polar, name, task_id, args):
    deadline = time.monotonic() + args.timeout
    if task_id is None:
        env = polar.cluster_environment(name)
        if env["state"] == "creating":
            task_id = env["taskId"]
    if task_id is not None:
        if not wait_task(polar, name, task_id, deadline):
            return 1
        env = polar.cluster_environment(name)
        if env.get("taskId") != task_id:
            raise ValueError("同名环境的任务 ID 已变化，停止跟踪")
    emit(name=name, taskId=env.get("taskId"), environment=env["state"],
         expiresAt=env.get("expiresAt"), error=env.get("error"))
    if env["state"] != "ready" or not env.get("members"):
        return 1
    passed = True
    for member in env["members"]:
        payload = polar.cluster_environment_log_follow(
            name, member=member["name"], timeout=deadline - time.monotonic())
        result, rc = verdict(payload, args.job)
        emit(name=name, member=member["name"], node=member.get("node"),
             bootstrap=payload["bootstrap"], truncated=payload.get("truncated", False),
             result=result, caseRC=rc)
        passed = passed and result == "passed"
    return 0 if passed else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("check", help="只读检查 token 和可见目录")
    run = commands.add_parser("run", help="提交一次新环境")
    run.add_argument("spec", nargs="?", default=".star/env.json")
    clone = commands.add_parser("clone", help="按已有托管环境创建新环境，不继承 TTL")
    clone.add_argument("source")
    resume = commands.add_parser("follow", help="只读跟踪已有环境")
    resume.add_argument("name")
    for cmd in (run, clone, resume):
        cmd.add_argument("--timeout", type=int, default=21600, help="总轮询秒数")
        cmd.add_argument("--job", default="automation", help="匹配 JOB_RESULT rc=N 的 JOB")
    log = commands.add_parser("log", help="读取一次引导日志，可能含项目敏感信息")
    log.add_argument("name")
    log.add_argument("--member")
    args = parser.parse_args()
    polar = client()
    if args.action == "check":
        check(polar)
        return 0
    if args.action == "log":
        emit(**polar.cluster_environment_log(args.name, member=args.member))
        return 0
    if args.timeout <= 0 or not args.job:
        parser.error("--timeout 必须为正数，--job 不能为空")
    if args.action == "follow":
        return follow(polar, args.name, None, args)
    if args.action == "run":
        spec = read_spec(args.spec)
        name = spec["name"]
        emit(submitting=name)
        accepted = polar.cluster_environment_create(spec)
    else:
        name = "ci-" + secrets.token_hex(6)
        emit(submitting=name, source=args.source)
        path = CLUSTER + "environments/" + quote(args.source, safe="") + "/clone"
        accepted = polar.request("POST", path, {"name": name})
    emit(name=name, taskId=accepted["taskId"])
    return follow(polar, name, accepted["taskId"], args)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except LightStarTimeout as exc:
        emit(error=str(exc), hint="轮询已停止，可用 follow 继续查看。远端任务未被取消")
        sys.exit(3)
    except (LightStarError, OSError, ValueError, KeyError, TypeError) as exc:
        emit(error=str(exc))
        sys.exit(2)
