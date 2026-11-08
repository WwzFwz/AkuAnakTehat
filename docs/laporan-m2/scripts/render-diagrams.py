"""Renders every diagrams/*.puml (except the shared theme) to assets/figures as SVG and PDF.

Needs Java, PyMuPDF, and a PlantUML jar at .local/report-tools/plantuml.jar of the
repository, or at the path in PLANTUML_JAR.
"""
import os
import shutil
import subprocess
import sys
from pathlib import Path

import fitz

HERE = Path(__file__).resolve().parents[1]
ROOT = HERE.parents[1]
DIAGRAMS = HERE / "diagrams"
FIGURES = HERE / "assets" / "figures"


def plantuml_jar() -> Path:
    candidates = [os.environ.get("PLANTUML_JAR"), ROOT / ".local/report-tools/plantuml.jar"]
    for candidate in candidates:
        if candidate and Path(candidate).is_file():
            return Path(candidate).resolve()
    sys.exit("PlantUML jar not found; set PLANTUML_JAR or run scripts/bootstrap-tools.ps1")


def main() -> None:
    sources = sorted(p for p in DIAGRAMS.glob("*.puml") if p.name != "theme.puml")
    if len(sys.argv) > 1:
        sources = [p for p in sources if p.stem in sys.argv[1:]]
    jar = plantuml_jar()
    subprocess.run(["java", "-jar", str(jar), "-tsvg", "-failfast2", *map(str, sources)], check=True, cwd=DIAGRAMS)
    FIGURES.mkdir(parents=True, exist_ok=True)
    for source in sources:
        svg = source.with_suffix(".svg")
        shutil.copyfile(svg, FIGURES / svg.name)
        with fitz.open(svg) as document:
            (FIGURES / f"{source.stem}.pdf").write_bytes(document.convert_to_pdf())
        svg.unlink()
        print(f"rendered {source.stem}")


if __name__ == "__main__":
    main()
