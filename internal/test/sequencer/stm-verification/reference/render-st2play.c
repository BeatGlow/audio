/* Headless first-pass capture from the pinned st2play reference. */
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

#include "st2play.h"
#include "stmload.h"

static int capture(st2_context_t *ctx, FILE *trace, FILE *pcm, uint32_t bound)
{
    bool visited[128][64] = {{ false }};
    uint32_t frame = 0;
    /* Align frame zero with the first note instead of the SDL startup lead-in. */
    ctx->current_frame = 1;
    st2_render_sample(ctx);
    if (fprintf(trace, "frame,order,pattern,row,tick,speed\n") < 0)
        return -1;

    while (frame < bound && ctx->loop_count == 0) {
        const unsigned order = ctx->order_current;
        const unsigned pattern = ctx->pattern_current;
        const unsigned row = ctx->channels[0].row - 1;
        const unsigned speed = ctx->ticks_per_row > 0 ? ctx->ticks_per_row : 1;
        const unsigned tick = speed - 1 - ctx->current_tick;
        if (order >= 128 || pattern >= 64 || row >= 64 || tick >= speed)
            return -1;
        if (tick == 0 && visited[order][row])
            break;
        visited[order][row] = true;
        if (fprintf(trace, "%u,%u,%u,%u,%u,%u\n", frame, order, pattern, row, tick, speed) < 0)
            return -1;
        uint32_t count = ctx->current_frame;
        if (count == 0)
            return -1;
        if (count > bound - frame)
            count = bound - frame;
        for (uint32_t j = 0; j < count; j++) {
            const uint8_t sample = st2_render_sample(ctx);
            const uint8_t high = sample ^ 0x80;
            const uint8_t pair[4] = {0, high, 0, high};
            if (fwrite(pair, sizeof pair, 1, pcm) != 1)
                return -1;
        }
        frame += count;
    }
    fprintf(stderr, "%u frames, %s\n", frame, frame == bound ? "frame limit" : "first pass");
    return 0;
}

static int normalize_terminator(st2_context_t *ctx, const char *name)
{
    uint8_t header[48];
    FILE *file = fopen(name, "rb");
    if (!file)
        return -1;
    const size_t size = fread(header, 1, sizeof header, file);
    fclose(file);
    if (size != sizeof header)
        return -1;
    const unsigned count = header[31] == 0 ? 64 : 128;
    for (unsigned i = 0; i < count; i++) {
        if (ctx->order_list_ptr[i] == 98 || ctx->order_list_ptr[i] == 99)
            return 0;
        if (ctx->order_list_ptr[i] == 255 ||
            (ctx->order_list_ptr[i] >= header[33] && i+1 < count &&
             (ctx->order_list_ptr[i+1] == 98 || ctx->order_list_ptr[i+1] == 99 ||
              ctx->order_list_ptr[i+1] == 255))) {
            /* Avoid reading undeclared patterns in the reference loader. */
            ctx->order_list_ptr[i] = 99;
            return 0;
        }
    }
    return -1;
}

int main(int argc, char **argv)
{
    if (argc != 6) {
        fprintf(stderr, "usage: %s rate seconds input.stm ticks.csv pcm.raw\n", argv[0]);
        return 2;
    }
    const int rate = atoi(argv[1]);
    const int seconds = atoi(argv[2]);
    if ((rate != 44100 && rate != 48000) || seconds < 1 || seconds > 3600)
        return 2;
    st2_context_t *ctx = st2_tracker_init();
    if (ctx == NULL)
        return 3;
    if (stm_load(ctx, argv[3]) != 0 || normalize_terminator(ctx, argv[3]) != 0) {
        st2_tracker_destroy(ctx);
        return 3;
    }
    st2_tracker_start(ctx, (uint16_t)rate);
    FILE *trace = fopen(argv[4], "w");
    FILE *pcm = fopen(argv[5], "wb");
    int status = trace && pcm ? capture(ctx, trace, pcm, (uint32_t)rate * seconds) : -1;
    if (trace && fclose(trace) != 0)
        status = -1;
    if (pcm && fclose(pcm) != 0)
        status = -1;
    st2_tracker_destroy(ctx);
    return status ? 4 : 0;
}
