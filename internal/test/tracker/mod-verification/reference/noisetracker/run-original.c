#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "m68k.h"

static uint8_t memory[1 << 24];
static unsigned raster;

unsigned int m68k_read_memory_8(unsigned int address)
{
    address &= 0xffffff;
    if (address == 0xdff006) return (raster++) & 255;
    return memory[address];
}

unsigned int m68k_read_memory_16(unsigned int address)
{
    return (m68k_read_memory_8(address) << 8) | m68k_read_memory_8(address + 1);
}

unsigned int m68k_read_memory_32(unsigned int address)
{
    return (m68k_read_memory_16(address) << 16) | m68k_read_memory_16(address + 2);
}

void m68k_write_memory_8(unsigned int address, unsigned int value)
{
    memory[address & 0xffffff] = value;
}

void m68k_write_memory_16(unsigned int address, unsigned int value)
{
    m68k_write_memory_8(address, value >> 8);
    m68k_write_memory_8(address + 1, value);
}

void m68k_write_memory_32(unsigned int address, unsigned int value)
{
    m68k_write_memory_16(address, value >> 16);
    m68k_write_memory_16(address + 2, value);
}

unsigned int m68k_read_disassembler_8(unsigned int address) { return m68k_read_memory_8(address); }
unsigned int m68k_read_disassembler_16(unsigned int address) { return m68k_read_memory_16(address); }
unsigned int m68k_read_disassembler_32(unsigned int address) { return m68k_read_memory_32(address); }

static int load(const char *name, unsigned address)
{
    FILE *f = fopen(name, "rb");
    if (!f) return -1;
    const size_t size = fread(memory + address, 1, sizeof memory - address, f);
    const int ok = size > 0 && !ferror(f);
    fclose(f);
    return ok ? 0 : -1;
}

static int run(unsigned entry)
{
    enum { stack = 0x4ffc, sentinel = 0x800 };
    m68k_write_memory_32(stack, sentinel);
    m68k_set_reg(M68K_REG_SP, stack);
    m68k_set_reg(M68K_REG_PC, entry);
    for (unsigned i = 0; i < 30000; ++i) {
        if (m68k_get_reg(NULL, M68K_REG_PC) == sentinel) return 0;
        m68k_execute(1);
    }
    return -1;
}

int main(int argc, char **argv)
{
    const int all_channels = argc == 5 && !strcmp(argv[4], "--all-channels");
    if ((argc != 4 && !all_channels) || load(argv[1], 0x1000) || load(argv[2], 0x58000)) return 1;
    const unsigned speed = m68k_read_memory_32(0x1008);
    const unsigned counter = m68k_read_memory_32(0x100c);
    const unsigned order = m68k_read_memory_32(0x1010);
    const unsigned row = m68k_read_memory_32(0x1014);
    const unsigned first_sample = m68k_read_memory_32(0x1018);
    m68k_write_memory_32(0, 0x5000);
    m68k_write_memory_32(4, 0x800);
    m68k_init();
    m68k_set_cpu_type(M68K_CPU_TYPE_68000);
    m68k_pulse_reset();
    if (run(0x1000)) return 2;
    fprintf(stderr, "first PCM four bytes after init: %08x\n", m68k_read_memory_32(m68k_read_memory_32(first_sample)));
    fputs("tick,nextorder,nextrow,subtick,speed,period0,volume0,led", stdout);
    if (all_channels) fputs(",period1,volume1,period2,volume2,period3,volume3", stdout);
    putchar('\n');
    for (unsigned t = 0; t < strtoul(argv[3], NULL, 10); ++t) {
        if (run(0x1004)) return 3;
        printf("%u,%u,%u,%u,%u,%u,%u,%u", t,
          m68k_read_memory_8(order), m68k_read_memory_16(row) / 16,
          m68k_read_memory_8(counter), m68k_read_memory_8(speed),
          m68k_read_memory_16(0xdff0a6), m68k_read_memory_16(0xdff0a8),
          !(m68k_read_memory_8(0xbfe001) & 2));
        if (all_channels) {
            for (unsigned ch = 1; ch < 4; ++ch) {
                printf(",%u,%u", m68k_read_memory_16(0xdff0a6 + 16 * ch),
                  m68k_read_memory_16(0xdff0a8 + 16 * ch));
            }
        }
        putchar('\n');
    }
    return 0;
}
