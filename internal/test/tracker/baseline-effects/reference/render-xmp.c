/* Render a fixed-length excerpt and tick trace using a separately built libxmp. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "xmp.h"

struct settings {
	int mode;
	int rate;
	int seconds;
	int volume;
};

static int render(xmp_context context, const struct settings *settings, FILE *trace, FILE *pcm)
{
	struct xmp_module_info module;
	int frames = 0;
	const int length = settings->rate * settings->seconds;
	xmp_get_module_info(context, &module);
	if (xmp_start_player(context, settings->rate, 0) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_MODE, settings->mode) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_AMP, 3) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_MIX, 100) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_INTERP, XMP_INTERP_LINEAR) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_DSP, 0) != 0 ||
	    xmp_set_player(context, XMP_PLAYER_VOLUME, settings->volume) != 0) {
		return -1;
	}
	fprintf(trace, "order,pattern,row,tick,frame,count,speed,bpm");
	for (int i = 0; i < module.mod->chn; i++) {
		fprintf(trace, ",sample%d,period%d,position%d,volume%d,pan%d", i, i, i, i, i);
	}
	fputc('\n', trace);
	while (frames < length && xmp_play_frame(context) == 0) {
		struct xmp_frame_info info;
		xmp_get_frame_info(context, &info);
		if (info.loop_count) {
			break;
		}
		int count = info.buffer_size / 4;
		fprintf(trace, "%d,%d,%d,%d,%d,%d,%d,%d", info.pos, info.pattern,
			info.row, info.frame, frames, count, info.speed, info.bpm);
		for (int i = 0; i < module.mod->chn; i++) {
			const struct xmp_channel_info *channel = &info.channel_info[i];
			fprintf(trace, ",%u,%u,%u,%u,%u", (unsigned)channel->sample,
				channel->period, channel->position, (unsigned)channel->volume, (unsigned)channel->pan);
		}
		fputc('\n', trace);
		count = count < length - frames ? count : length - frames;
		/* libxmp provides native-endian signed 16-bit stereo. Write LE. */
		const short *samples = info.buffer;
		for (int i = 0; i < count * 2; i++) {
			unsigned short value = (unsigned short)samples[i];
			fputc(value & 255, pcm);
			fputc(value >> 8, pcm);
		}
		frames += count;
	}
	xmp_end_player(context);
	return frames != length || ferror(trace) || ferror(pcm);
}

int main(int argc, char **argv)
{
	if (argc != 8) {
		fprintf(stderr, "usage: %s profile rate seconds volume module trace.csv pcm.raw\n", argv[0]);
		return 1;
	}
	struct settings settings = { 0, atoi(argv[2]), atoi(argv[3]), atoi(argv[4]) };
	if (strcmp(argv[1], "mod") == 0) {
		settings.mode = XMP_MODE_PROTRACKER;
	} else if (strcmp(argv[1], "xm") == 0) {
		settings.mode = XMP_MODE_FT2;
	} else if (strcmp(argv[1], "s3m") == 0) {
		settings.mode = XMP_MODE_ST3;
	} else if (strcmp(argv[1], "it") == 0) {
		settings.mode = XMP_MODE_ITSMP;
	} else {
		fprintf(stderr, "unknown profile %s\n", argv[1]);
		return 1;
	}
	if ((settings.rate != 44100 && settings.rate != 48000) ||
	    settings.seconds < 1 || settings.seconds > 120 ||
	    settings.volume < 1 || settings.volume > 100) {
		fprintf(stderr, "invalid reference render settings\n");
		return 1;
	}
	xmp_context context = xmp_create_context();
	if (context == NULL || xmp_load_module(context, argv[5]) != 0) {
		fprintf(stderr, "could not open module %s\n", argv[5]);
		if (context != NULL) {
			xmp_free_context(context);
		}
		return 1;
	}
	FILE *trace = fopen(argv[6], "w");
	FILE *pcm = fopen(argv[7], "wb");
	int status = trace == NULL || pcm == NULL || render(context, &settings, trace, pcm) != 0;
	if (trace != NULL && fclose(trace) != 0) {
		status = 1;
	}
	if (pcm != NULL && fclose(pcm) != 0) {
		status = 1;
	}
	xmp_release_module(context);
	xmp_free_context(context);
	return status;
}
