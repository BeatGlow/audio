#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

#include "it_d_rm.h"
#include "it_music.h"

/* The capture invokes the original mixer directly at tracker tick boundaries. */
bool openMixer(int32_t rate, int32_t block) { (void)rate; (void)block; return true; }
void closeMixer(void) {}
void lockMixer(void) {}
void unlockMixer(void) {}

int main(int argc, char **argv)
{
	if (argc != 6)
		return 2;
	const int rate = atoi(argv[1]);
	const int seconds = atoi(argv[2]);
	if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > 3600)
		return 2;
	if (!Music_Init(rate, 4096, DRIVER_WAVWRITER) || Music_LoadFromFile(argv[3]) != LOAD_OK)
		return 3;
	FILE *trace = fopen(argv[4], "w");
	FILE *pcm = fopen(argv[5], "wb");
	if (trace == NULL || pcm == NULL)
		return 4;

	int16_t buffer[8192];
	int frames = 0;
	fprintf(trace, "frame,order,pattern,row,speed,tempo\n");
	WAVRender_Flag = true;
	Music_PrepareWAVRender();
	while (frames < rate * seconds)
	{
		Update();
		if (Song.StopSong)
			break;
		fprintf(trace, "%d,%u,%u,%u,%u,%u\n", frames, Song.CurrentOrder,
			Song.CurrentPattern, Song.CurrentRow, Song.CurrentSpeed, Song.Tempo);
		DriverMixSamples();
		int n = DriverPostMix(buffer, 0);
		if (n < 1 || n > 4096)
			return 5;
		if (n > rate * seconds - frames)
			n = rate * seconds - frames;
		for (int i = 0; i < 2 * n; i++)
		{
			uint16_t sample = (uint16_t)buffer[i];
			fputc(sample & 255, pcm);
			fputc(sample >> 8, pcm);
		}
		frames += n;
	}
	int status = ferror(trace) || ferror(pcm);
	status |= fclose(trace);
	status |= fclose(pcm);
	Music_FreeSong();
	Music_Close();
	return status;
}
