#!/usr/bin/env python3
"""Install the one-pass audit harness in a fresh copy of the pinned PT2 source."""

import argparse
from pathlib import Path


HARNESS = Path(__file__).resolve().parents[2] / "baseline-effects/reference/render-pt2.c"


def insert(path, anchor, text):
    source = path.read_text()
    if source.count(anchor) != 1:
        raise ValueError(f"{path} is not a fresh copy of the pinned source: {anchor!r}")
    path.write_text(source.replace(anchor, text, 1))


def prepare(source):
    insert(source / "pt2_main.c", "int main(", "int pt2GuiMain(")
    insert(source / "pt2_paula.c", "void paulaWriteWord(uint32_t address, uint16_t data16)\n{", """\
uint16_t auditOutputPeriod[PAULA_VOICES], auditOutputVolume[PAULA_VOICES];

void paulaWriteWord(uint32_t address, uint16_t data16)
{
	if (address >= 0xDFF0A0 && address < 0xDFF0E0) {
		const uint32_t offset = address - 0xDFF0A0;
		if ((offset & 15) == 6) auditOutputPeriod[offset >> 4] = data16;
		if ((offset & 15) == 8) auditOutputVolume[offset >> 4] = data16;
	}
""")
    insert(source / "pt2_replayer.c", "static void updateUIPositions(void)\n{", """\
static void updateUIPositions(void)
{
	// The headless renderer still needs the played coordinates in MOD2WAV mode.
	if (editor.mod2WavOngoing) {
		song->currRow = song->row;
		song->currPos = modPos;
		song->currPattern = modPattern;
	}
""")
    with (source / "pt2_replayer.c").open("a") as replayer:
        replayer.write("\nint32_t auditTempo(void) { return modBPM; }\n")
    with (source / "pt2_audio.c").open("a") as audio:
        audio.write("\n#define MOD_AUDIT_REGISTERS\n")
        audio.write(HARNESS.read_text())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="root of a fresh pinned ProTracker clone")
    prepare(parser.parse_args().source / "src")
