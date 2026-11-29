/* Append to the pinned pt2_audio.c and rename the GUI main before building.
 * The harness uses the clone's loader, tick replayer and Paula output. */
#include "pt2_module_loader.h"

static float referenceMixLeft[8192], referenceMixRight[8192];

static int renderReference(FILE *trace, FILE *pcm, uint32_t length)
{
	uint32_t frame = 0;
	uint64_t fraction = 0;
	int16_t samples[8192];
	fprintf(trace, "order,pattern,row,tick,frame,count,speed,bpm");
	for (int ch = 0; ch < PAULA_VOICES; ch++) {
		fprintf(trace, ",sample%d,period%d,volume%d,offset%d,length%d,loop%d,looplen%d",
			ch, ch, ch, ch, ch, ch, ch);
	}
	fputc('\n', trace);
	while (frame < length && editor.songPlaying && tickReplayer()) {
		uint32_t count = audio.samplesPerTickInt;
		fraction += audio.samplesPerTickFrac;
		count += fraction >> BPM_FRAC_BITS;
		fraction &= BPM_FRAC_MASK;
		fprintf(trace, "%u,%u,%d,%d,%u,%u,%d,%d", (unsigned)song->currPos,
			(unsigned)song->currPattern, song->currRow, song->tick,
			frame, count, song->speed, song->currBPM);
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
		fputc('\n', trace);
		if (count > length - frame) {
			count = length - frame;
		}
		outputAudio(samples, count);
		for (uint32_t i = 0; i < count * 2; i++) {
			unsigned value = (uint16_t)samples[i];
			fputc(value & 255, pcm);
			fputc(value >> 8, pcm);
		}
		frame += count;
	}
	return frame != length || ferror(trace) || ferror(pcm);
}

int main(int argc, char **argv)
{
	if (argc != 6) {
		fprintf(stderr, "usage: %s rate seconds module trace.csv pcm.raw\n", argv[0]);
		return 1;
	}
	int rate = atoi(argv[1]), seconds = atoi(argv[2]);
	if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > 120) {
		fprintf(stderr, "invalid reference render settings\n");
		return 1;
	}
	config.maxSampleLength = 65534;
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
	editor.timingMode = TEMPO_MODE_CIA;
	editor.playMode = PLAY_MODE_NORMAL;
	paulaSetup(2 * rate, MODEL_A1200);
	paulaDisableFilters();
	setLEDFilter(false);
	audioSetStereoSeparation(100);
	generateBpmTable(rate, false);
	modSetTempo(125, false);
	modSetSpeed(6);
	modPlay(DONT_SET_PATTERN, 0, DONT_SET_ROW);
	FILE *trace = fopen(argv[4], "w");
	FILE *pcm = fopen(argv[5], "wb");
	int status = trace == NULL || pcm == NULL || renderReference(trace, pcm, rate * seconds) != 0;
	if (trace != NULL && fclose(trace) != 0) {
		status = 1;
	}
	if (pcm != NULL && fclose(pcm) != 0) {
		status = 1;
	}
	modFree();
	return status;
}
