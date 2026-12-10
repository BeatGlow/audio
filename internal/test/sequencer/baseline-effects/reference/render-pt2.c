/* Append to the pinned pt2_audio.c and rename the GUI main before building.
 * The harness uses the clone's loader, tick replayer and Paula output. */
#include "pt2_module_loader.h"

static float referenceMixLeft[8192], referenceMixRight[8192];

#ifdef MOD_AUDIT_REGISTERS
extern uint16_t auditOutputPeriod[PAULA_VOICES], auditOutputVolume[PAULA_VOICES];
int32_t auditTempo(void);
#endif

static void writePCM(FILE *pcm, uint32_t count)
{
	int16_t samples[8192];
	outputAudio(samples, count);
	for (uint32_t i = 0; i < count * 2; i++) {
		unsigned value = (uint16_t)samples[i];
		fputc(value & 255, pcm);
		fputc(value >> 8, pcm);
	}
}

static int renderReference(FILE *trace, FILE *pcm, uint32_t length, bool onePass)
{
	uint32_t frame = 0;
	uint64_t fraction = 0;
	fprintf(trace, "order,pattern,row,tick,frame,count,speed,bpm");
	for (int ch = 0; ch < PAULA_VOICES; ch++) {
		fprintf(trace, ",sample%d,period%d,volume%d,offset%d,length%d,loop%d,looplen%d",
			ch, ch, ch, ch, ch, ch, ch);
	}
#ifdef MOD_AUDIT_REGISTERS
	for (int ch = 0; ch < PAULA_VOICES; ch++) {
		fprintf(trace, ",outputperiod%d,outputvolume%d", ch, ch);
	}
#endif
	fputc('\n', trace);
	bool ended = false;
	while (frame < length && editor.songPlaying) {
		const bool playing = tickReplayer();
		if (!playing && !onePass) {
			break;
		}
		uint32_t count = audio.samplesPerTickInt;
		fraction += audio.samplesPerTickFrac;
		count += fraction >> BPM_FRAC_BITS;
		fraction &= BPM_FRAC_MASK;
#ifdef MOD_AUDIT_REGISTERS
		const int bpm = auditTempo();
#else
		const int bpm = song->currBPM;
#endif
		fprintf(trace, "%u,%u,%d,%d,%u,%u,%d,%d", (unsigned)song->currPos,
			(unsigned)song->currPattern, song->currRow, song->tick,
			frame, count, song->speed, bpm);
		for (int ch = 0; ch < PAULA_VOICES; ch++) {
			const moduleChannel_t *state = &song->channels[ch];
			int offset = -1;
			int loop = -1;
			if (state->n_start != NULL) {
				const int8_t *base = song->sampleData + song->samples[state->n_samplenum].offset;
				offset = state->n_start - base;
				loop = state->n_loopstart == NULL ? -1 : state->n_loopstart - base;
			}
			fprintf(trace, ",%u,%u,%d,%d,%d,%d,%d", state->n_start != NULL ? state->n_samplenum + 1 : 0,
				state->n_period & 0xfff, state->n_volume, offset, 2 * state->n_length, loop, 2 * state->n_replen);
		}
#ifdef MOD_AUDIT_REGISTERS
		for (int ch = 0; ch < PAULA_VOICES; ch++) {
			fprintf(trace, ",%u,%u", (unsigned)auditOutputPeriod[ch], (unsigned)auditOutputVolume[ch]);
		}
#endif
		fputc('\n', trace);
		if (count > length - frame) {
			count = length - frame;
		}
		writePCM(pcm, count);
		frame += count;
		if (onePass && (!playing || !editor.songPlaying)) {
			ended = true;
			break;
		}
	}
	if (onePass) {
		fprintf(stderr, "%s at %u frames\n", ended ? "end of song" : "duration bound", frame);
		if (ended) {
			// Capture enough trailing PCM to compare the mixer's fixed delay through EOF.
			writePCM(pcm, 32);
		}
	}
	return (onePass ? !ended : frame != length) || ferror(trace) || ferror(pcm);
}

int main(int argc, char **argv)
{
	const bool onePass = argc == 7 && strcmp(argv[6], "--one-pass") == 0;
	if (argc != 6 && !onePass) {
		fprintf(stderr, "usage: %s rate seconds module trace.csv pcm.raw [--one-pass]\n", argv[0]);
		return 1;
	}
#ifndef MOD_AUDIT_REGISTERS
	if (onePass) {
		fputs("--one-pass requires prepare-pt2.py\n", stderr);
		return 1;
	}
#endif
	int rate = atoi(argv[1]), seconds = atoi(argv[2]);
	if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > (onePass ? 900 : 120)) {
		fprintf(stderr, "invalid reference render settings\n");
		return 1;
	}
	// MOD sample lengths are stored as unsigned 16-bit word counts.
	config.maxSampleLength = UINT16_MAX * 2;
	song = modLoad(argv[3]);
	if (song == NULL) {
		fprintf(stderr, "could not open module %s\n", argv[3]);
		return 1;
	}
	audio.locked = true;
	audio.outputRate = rate;
	audio.oversamplingFlag = true;
	fMixBufferL = referenceMixLeft;
	fMixBufferR = referenceMixRight;
	const bool vblank = getenv("PT2_CAPTURE_PAL_VBLANK") != NULL;
	editor.timingMode = vblank ? TEMPO_MODE_VBLANK : TEMPO_MODE_CIA;
	editor.playMode = PLAY_MODE_NORMAL;
	paulaSetup(2 * rate, MODEL_A1200);
	paulaDisableFilters();
	setLEDFilter(false);
	audioSetStereoSeparation(100);
	generateBpmTable(rate, vblank);
	modSetTempo(125, false);
	modSetSpeed(6);
	modPlay(DONT_SET_PATTERN, 0, DONT_SET_ROW);
	if (onePass) {
		editor.mod2WavOngoing = true;
	}
	FILE *trace = fopen(argv[4], "w");
	FILE *pcm = fopen(argv[5], "wb");
	int status = trace == NULL || pcm == NULL || renderReference(trace, pcm, rate * seconds, onePass) != 0;
	if (trace != NULL && fclose(trace) != 0) {
		status = 1;
	}
	if (pcm != NULL && fclose(pcm) != 0) {
		status = 1;
	}
	modFree();
	return status;
}
