"""Build the portable PolarStar skill from the checked-out skill and SDK."""

from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile


ROOT = Path(__file__).resolve().parents[2]
SKILL = ROOT / "docs" / "automation" / "polarstar-env"


def package(target):
    # Explicit inputs keep project specs, logs, caches and local credentials out.
    files = {
        name: SKILL / name for name in (
            "SKILL.md", "agents/openai.yaml", "assets/env.example.json",
            "references/polarstar.md", "scripts/run_env.py",
        )
    }
    for name in ("__init__.py", "client.py", "errors.py"):
        files["scripts/lightstar/" + name] = ROOT / "python" / "lightstar" / name
    files["LICENSE"] = ROOT / "LICENSE"
    target.parent.mkdir(parents=True, exist_ok=True)
    with ZipFile(target, "w", compression=ZIP_DEFLATED) as archive:
        for name, source in files.items():
            archive.write(source, SKILL.name + "/" + name)


if __name__ == "__main__":
    output = ROOT / "build" / "polarstar-env.zip"
    package(output)
    print(output)
