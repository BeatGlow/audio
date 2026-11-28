/* Headless tick and PCM capture from the pinned st3play reference. */
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "dig.h"

bool renderToWavFlag = true;

bool openMixer(int32_t rate, int32_t block) { (void)rate; (void)block; return true; }
void closeMixer(void) {}
void lockMixer(void) {}
void unlockMixer(void) {}

enum { block_frames = 8192 };

static int write_pcm(FILE *file, const int16_t *samples, unsigned frames)
{
    for (unsigned i = 0; i < frames * 2; ++i) {
        uint16_t word = (uint16_t)samples[i];
        if (fputc(word & 255, file) == EOF || fputc(word >> 8, file) == EOF)
            return -1;
    }
    return 0;
}

static int capture(FILE *trace, FILE *pcm, uint32_t max_frames)
{
    int16_t samples[block_frames * 2];
    bool visited[MAX_ORDERS][64] = {{ false }};
    uint32_t frame = 0;
    bool restart = false;
    if (fprintf(trace, "frame,order,pattern,row,tick,speed\n") < 0)
        return -1;

    WAVRender_Flag = true;
    while (frame < max_frames && WAVRender_Flag) {
        int order = song.np_ord - 1;
        int pattern = song.np_pat;
        int tick = song.musiccount;
        int row = song.np_row - (tick == 0 && song.patterndelay > 0);
        if (order < 0 || order >= MAX_ORDERS || row < 0 || row >= 64)
            return -1;
        if (tick == 0 && song.np_patoff == -1 && song.patloopcount == 0 &&
            visited[order][row]) {
            restart = true;
            break;
        }
        visited[order][row] = true;

        /* The first frame advances exactly one tick and initializes the
         * sample counter. The rest of the block stays within that tick. */
        musmixer(samples, 1);
        if (fprintf(trace, "%u,%d,%d,%d,%d,%u\n",
                    frame, order, pattern, row, tick, song.musicmax) < 0 ||
            write_pcm(pcm, samples, 1) != 0)
            return -1;
        ++frame;
        unsigned remaining = audio.tickSampleCounter;
        if (remaining > max_frames - frame)
            remaining = max_frames - frame;
        while (remaining != 0) {
            unsigned count = remaining > block_frames ? block_frames : remaining;
            musmixer(samples, (int32_t)count);
            if (write_pcm(pcm, samples, count) != 0)
                return -1;
            remaining -= count;
            frame += count;
        }
    }

    fprintf(stderr, "%u frames, %s\n", frame, restart ? "order restart" :
            WAVRender_Flag ? "frame limit" : "order terminator");
    return 0;
}

int main(int argc, char **argv)
{
    if (argc != 7) {
        fprintf(stderr, "usage: %s rate seconds sbpro|gus input.s3m ticks.csv pcm.raw\n", argv[0]);
        return 2;
    }
    int rate = atoi(argv[1]);
    int seconds = atoi(argv[2]);
    int card = strcmp(argv[3], "sbpro") == 0 ? SOUNDCARD_SBPRO : SOUNDCARD_GUS;
    if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > 3600 ||
        (strcmp(argv[3], "sbpro") != 0 && strcmp(argv[3], "gus") != 0))
        return 2;

    /* Match the stock CLI's default mixing gain of 256. */
    audio.fMixingVol = 32768.0f;
    if (!initMusic(rate, block_frames) || !load_st3(argv[4], card) || !zplaysong(0)) {
        fprintf(stderr, "st3play could not load or start %s\n", argv[4]);
        closeMusic();
        return 3;
    }

    FILE *trace = fopen(argv[5], "w");
    FILE *pcm = fopen(argv[6], "wb");
    int status = trace && pcm ? capture(trace, pcm, (uint32_t)rate * seconds) : -1;
    if (trace && fclose(trace) != 0)
        status = -1;
    if (pcm && fclose(pcm) != 0)
        status = -1;
    closeMusic();
    return status ? 4 : 0;
}
