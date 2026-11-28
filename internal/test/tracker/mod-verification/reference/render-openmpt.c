/* Independent row and PCM capture through the pinned libopenmpt C API. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "libopenmpt/libopenmpt.h"

static openmpt_module *load(const char *path, const char *mode)
{
	FILE *file = fopen(path, "rb");
	if (!file) {
		return NULL;
	}
	if (fseek(file, 0, SEEK_END) != 0) {
		fclose(file);
		return NULL;
	}
	long size = ftell(file);
	if (size <= 0 || size > 256L * 1024 * 1024 || fseek(file, 0, SEEK_SET) != 0) {
		fclose(file);
		return NULL;
	}
	void *bytes = malloc((size_t)size);
	if (!bytes) {
		fclose(file);
		return NULL;
	}
	size_t got = fread(bytes, 1, (size_t)size, file);
	int closed = fclose(file);
	if (got != (size_t)size || closed != 0) {
		free(bytes);
		return NULL;
	}
	openmpt_module_initial_ctl settings[] = {
		{"play.at_end", "stop"},
		{"dither", "0"},
		{"render.resampler.emulate_amiga", strcmp(mode, "amiga") == 0 ? "1" : "0"},
		{"render.resampler.emulate_amiga_type", "unfiltered"},
		{NULL, NULL},
	};
	int error = 0;
	const char *message = NULL;
	openmpt_module *module = openmpt_module_create_from_memory2(bytes, (size_t)size,
		openmpt_log_func_silent, NULL, NULL, NULL, &error, &message, settings);
	if (message) {
		fprintf(stderr, "%s\n", message);
		openmpt_free_string(message);
	}
	free(bytes);
	return module;
}

static int capture(openmpt_module *module, int rate, int frames, FILE *trace, FILE *pcm)
{
	int order = -1, row = -1, speed = -1;
	double tempo = -1;
	fprintf(trace, "frame,order,pattern,row,speed,tempo\n");
	for (int frame = 0; frame < frames; ++frame) {
		int16_t stereo[2];
		if (openmpt_module_read_interleaved_stereo(module, rate, 1, stereo) != 1) {
			return openmpt_module_error_get_last(module) != 0;
		}

		int next_order = openmpt_module_get_current_order(module);
		int next_row = openmpt_module_get_current_row(module);
		int next_speed = openmpt_module_get_current_speed(module);
		double next_tempo = openmpt_module_get_current_tempo2(module);
		if (next_order != order || next_row != row || next_speed != speed || next_tempo != tempo) {
			order = next_order;
			row = next_row;
			speed = next_speed;
			tempo = next_tempo;
			fprintf(trace, "%d,%d,%d,%d,%d,%.12g\n", frame, order,
				openmpt_module_get_current_pattern(module), row, speed, tempo);
		}
		for (int ch = 0; ch < 2; ++ch) {
			uint16_t bits = (uint16_t)stereo[ch];
			fputc(bits & 255, pcm);
			fputc(bits >> 8, pcm);
		}
	}
	return ferror(trace) || ferror(pcm);
}

int main(int argc, char **argv)
{
	if (argc != 8) {
		fprintf(stderr, "usage: %s rate seconds linear|amiga gain_mb module trace.csv pcm.raw\n", argv[0]);
		return 1;
	}
	int rate = atoi(argv[1]), seconds = atoi(argv[2]), gain = atoi(argv[4]);
	if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > 600 ||
	    (strcmp(argv[3], "linear") != 0 && strcmp(argv[3], "amiga") != 0)) {
		fprintf(stderr, "invalid OpenMPT reference settings\n");
		return 1;
	}
	openmpt_module *module = load(argv[5], argv[3]);
	if (!module) {
		fprintf(stderr, "could not open module %s\n", argv[5]);
		return 1;
	}
	const char *tracker = openmpt_module_get_metadata(module, "tracker");
	const char *version = openmpt_get_string("library_version");
	fprintf(stderr, "libopenmpt %s, tracker=%s, mode=%s, gain=%d mB\n", version, tracker, argv[3], gain);
	openmpt_free_string(version);
	openmpt_free_string(tracker);
	int status = 1;
	if (openmpt_module_set_repeat_count(module, 0) &&
	    openmpt_module_set_render_param(module, OPENMPT_MODULE_RENDER_MASTERGAIN_MILLIBEL, gain) &&
	    openmpt_module_set_render_param(module, OPENMPT_MODULE_RENDER_STEREOSEPARATION_PERCENT, 100) &&
	    openmpt_module_set_render_param(module, OPENMPT_MODULE_RENDER_INTERPOLATIONFILTER_LENGTH, 2) &&
	    openmpt_module_set_render_param(module, OPENMPT_MODULE_RENDER_VOLUMERAMPING_STRENGTH, 0)) {
		FILE *trace = fopen(argv[6], "w");
		FILE *pcm = fopen(argv[7], "wb");
		status = !trace || !pcm || capture(module, rate, rate * seconds, trace, pcm);
		if (trace && fclose(trace) != 0) {
			status = 1;
		}
		if (pcm && fclose(pcm) != 0) {
			status = 1;
		}
	}
	openmpt_module_destroy(module);
	return status;
}
