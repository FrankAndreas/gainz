"""Writes ../casefold.txt, Python's str.casefold which the people's names are compared with. Only needed for a newer
Unicode version (the file is from Python 3.14, Unicode 16). From the repository's root, with nothing installed:

    docker run --rm --user "$(id -u):$(id -g)" -v "$PWD":/src python:3.14-slim python /src/backend/internal/people/testdata/casefold.py
"""

import sys
import unicodedata
from pathlib import Path

folds = {c: chr(c).casefold() for c in range(0x110000) if not 0xD800 <= c < 0xE000 and chr(c).casefold() != chr(c)}
lines = [f"{c:04X} {' '.join(f'{ord(f):04X}' for f in fold)}" for c, fold in folds.items()]
(Path(__file__).resolve().parents[1] / "casefold.txt").write_text("".join(line + "\n" for line in lines))
print("Python", sys.version.split()[0], "Unicode", unicodedata.unidata_version)
