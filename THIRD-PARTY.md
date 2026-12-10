# Third-party notices

BeatGlow Audio includes code, tables, and test fixtures derived from the projects below, and each entry carries its copyright notices.

Components are BeatGlow paths. A commit line says "no commit recorded" where the project notes name none. License texts are collected at the end, and some projects also keep their original license file in the tree because the license requires it.

## Code and data

**internal/alac**: derived from *saprobe-alac* (Apache-2.0), upstream URL not recorded, no commit recorded.

The Apache-2.0 license requires the license text and the source headers to stay with this code. The original license file, the notice file, and the headers in the Go files stay in place: [LICENSE.md](internal/alac/LICENSE.md) and [NOTICE.md](internal/alac/NOTICE.md). NOTICE.md reads:

```text
# Upstream notice

saprobe-alac
Copyright Mycophonic.

Files in `internal/alac` that carry the
Mycophonic notice are licensed under the Apache License, Version 2.0.

The ALAC packet encoder and decoder were verified against Apple and FFmpeg.
Apple publishes the magic cookie format and its reference implementation.
See the [Apple Lossless Audio Codec project](https://macosforge.github.io/alac/).
```

```text
Copyright Mycophonic.

Copyright 2026 Mycophonic.

Copyright (c) 2026 Wijnand Modderman-Lenstra
```

**internal/crc**: derived from *tphakala/simd (crc package, v1.16.0)* (MIT), <https://github.com/tphakala/simd>, no commit recorded (tag v1.16.0).

```text
Copyright (c) 2025 Tomi P. Hakala
```

**internal/dolby**: derived from *MixMusic (ac3 package, v0.5.10)* (MIT, the upstream MIT license option), <https://github.com/fzn0x/mixmusic>, 86aa8928a30297b31506a920b2baf6693556b9be.

The imported Go files are ac3.go, aht.go, bitalloc.go, bits.go, block.go, decoder.go, eac3.go, frame.go, mantissa.go, spx.go, tables.go, transform.go, and vq.go. The upstream license is at <https://github.com/fzn0x/mixmusic/blob/86aa8928a30297b31506a920b2baf6693556b9be/docs/license.md>.

```text
Copyright (c) 2026 MixMusic contributors

Copyright (c) 2026 Wijnand Modderman-Lenstra
```

**internal/dsd (DSD decimator)**: derived from *dsd2pcm by Sebastian Gesemann, through the clivem fork* (BSD-2-Clause), <https://github.com/clivem/dsd2pcm>, 6cfb3bad54c103a74f15f0399fa8f435ecc3592a.

The upstream file is [dsd2pcm.c](https://github.com/clivem/dsd2pcm/blob/6cfb3bad54c103a74f15f0399fa8f435ecc3592a/dsd2pcm.c). The Go code is `internal/dsd/bitstream_filter.go`.

```text
Copyright 2009, 2011 Sebastian Gesemann. All rights reserved.

Additions (c) Adrian Smith, 2013 under the same license terms.
```

**internal/dsd (SACD image and remote readers, DST decoding)**: derived from *sacd-spec* (CC BY 4.0), <https://github.com/aclater/sacd-spec>, a678601565d8577360542b69a495e9f01df87468.

These are clean-room implementations based on the specification, covering `sacd_image.go`, `sacd_remote.go`, and `dst.go`. The project notes record no copyright line. Licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

**internal/wavpack (DSD unpacker, `dsd.go`)**: derived from *WavPack 5.9.0* (BSD-3-Clause), <https://github.com/dbry/WavPack>, no commit recorded (tag 5.9.0).

```text
Copyright (c) 1998 - 2025 David Bryant
All rights reserved.
```

**internal/m4a**: derived from *go-m4a (v0.8.0)* (MIT), <https://github.com/tphakala/go-m4a>, 2e7f236ef368cb9ac53c49f507cd17141c3aa3b6.

```text
Copyright (c) 2026 Tomi P. Hakala
Copyright (c) 2026 Wijnand Modderman-Lenstra (BeatGlow modifications)
```

**internal/opus/pion**: derived from *Pion Opus (v0.1.0)* (MIT), <https://github.com/pion/opus>, eb60bfd0e51a58e122fcfd0c0df027b014db7daa.

The Go files carried the SPDX-FileCopyrightText line above in their headers. This fork keeps the decoding path only.

```text
Copyright (c) 2018

Copyright (c) 2026 Wijnand Modderman-Lenstra

SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
```

**internal/truehd**: derived from *truehd crate of truehdd* (Apache-2.0), <https://github.com/truehdd/truehdd>, 1f626f03c565b2fe71dab4a683c6fea61165cd03 (retrieved November 27, 2026).

The Apache-2.0 license requires the license text and a statement of changes to stay with this code. The original license file stays in place as [LICENSE.md](internal/truehd/LICENSE.md), and the Go files keep their one-line headers. LICENSE.md holds the root license that `truehd/LICENSE` points to in the upstream tree and the upstream `truehd/NOTICE` attribution. The port uses these upstream modules:

- Framing and presentations: `process/{extract,mod}.rs` and `structs/{access_unit,sync,substream,restart_header}.rs`
- PCM: `process/decode.rs`, `structs/{block,channel,filter,matrix}.rs`, and `utils/dither.rs`
- Huffman and checksums: `utils/{bitstream_io,crc}.rs`

```text
truehd

Copyright 2025-2026 Rainbaby

Upstream project: https://github.com/truehdd/truehdd

Copyright (c) 2026 Wijnand Modderman-Lenstra (BeatGlow modifications, MIT)
```

**internal/st3sinc**: derived from *st3play* (BSD-3-Clause), <https://github.com/8bitbubsy/st3play>, no commit recorded.

The Kaiser-windowed resampling kernel.

```text
Copyright (c) 2021-2025, Olav Sørensen
All rights reserved.
```

**synth/opl**: derived from *st3play* (BSD-3-Clause), <https://github.com/8bitbubsy/st3play>, no commit recorded.

The envelope generator, operator oscillator and register decode in `chip.go`, `registers.go` and `output.go`, and the exp and log-sin tables in `tables.go`, from st3play's port of the public-domain Opal emulator. The YM3526, Y8950 and YMF262 support, rhythm mode, ADPCM and the timers are not derived from it.

```text
Copyright (c) 2021-2025, Olav Sørensen
All rights reserved.
```

**synth/opl**: derived from *OpenMPT* (BSD-3-Clause), <https://github.com/OpenMPT/openmpt>, 633f8e94bfd61d4af3b102f9b6b85a20da8aea51.

The Opal bug fixes that st3play's port took from OpenMPT's custom Opal library.

```text
Copyright (c) 2004-2026, OpenMPT Project Developers and Contributors
Copyright (c) 1997-2003, Olivier Lapicque
All rights reserved.
```

**synth (default OPL2 General MIDI bank, `opl_gm.go`)**: derived from *Freedoom GENMIDI* (BSD-3-Clause), <https://github.com/freedoom/freedoom/tree/master/lumps/genmidi>, e4ec24d19314207ec17e991b473d8a15f0caeca9.

The 128 melodic and 47 percussion instruments: the OPL2 register values from the `.sbi` files under `lumps/genmidi/instruments`, and the voice pairs, note offsets, fixed notes and fine tuning from `config.py`. Freedoom's README says the set started from the OpenBSD kernel instruments, `opl2_instrs` in NetBSD's `sys/dev/ic/oplinstrs.c` (revision 1.7, <https://cvsweb.netbsd.org/bsdweb.cgi/src/sys/dev/ic/oplinstrs.c>), which Lennart Augustsson added in 1998. At the commit above, one of the 128 melodic voice patches still matches that table, so the NetBSD notice is kept too.

```text
Copyright © 2001-2024
Contributors to the Freedoom project.  All rights reserved.
```

```text
Copyright (c) 1998, 2008 The NetBSD Foundation, Inc.
All rights reserved.
```

**media/sequencer/s3m**: derived from *st3play* (BSD-3-Clause), <https://github.com/8bitbubsy/st3play>, no commit recorded.

The Sound Blaster Pro mixer routine and the GF1 driver behavior.

```text
Copyright (c) 2021-2025, Olav Sørensen
All rights reserved.
```

**media/sequencer/stm**: derived from *st2play* (Apache-2.0), <https://github.com/viiri/st2play>, no commit recorded (the notes name the master branch).

The replay arithmetic in `replay.go` follows st2play. The Apache-2.0 license requires the license text to stay with this code. The original license file stays in place as [LICENSE.st2play](media/sequencer/stm/LICENSE.st2play), and the header in `replay.go` stays too.

```text
Copyright 2017 Sergei "x0r" Kolzun
```

**media/sequencer/sid/internal/songlengths (`Songlengths.md5`, `songlengths_table.go`)**: derived from *High Voltage SID Collection (HVSC) song length database* (distributed by HVSC as freeware), <https://hvsc.c64.org/>, release 85 (no commit).

The HVSC team publishes the file with each release. `songlengths_table.go` is a compact encoding of the same data.

```text
The file carries no copyright notice or license text.
```

## Test fixtures

Third-party test fixtures keep their source and license here. Fixtures that BeatGlow generated from synthetic signals are not listed.

| Fixtures | Source | License |
| --- | --- | --- |
| `internal/dts/testdata`: `core-51.dts`, `xll-51.dts`, `xll-71-residual.dts`, `xll-xch-61.dts` (derived), and `xll-51-{L,R,C,LFE,Ls,Rs}.wav` | [dcadec-samples at 8665d5718888f2b9192516f86014cc3642ed653a](https://github.com/foo86/dcadec-samples/tree/8665d5718888f2b9192516f86014cc3642ed653a), with the corpus [notice](https://github.com/foo86/dcadec-samples/blob/8665d5718888f2b9192516f86014cc3642ed653a/README) | Public domain |
| `testdata/heavy/flac/cellar-subset-55.flac` | Subset file 55 of the [IETF CELLAR FLAC test files at aa7b0c6cf32994c106ae517a08134c28a96ff5b2](https://github.com/ietf-wg-cellar/flac-test-files/tree/aa7b0c6cf32994c106ae517a08134c28a96ff5b2), FLAC decoder testbench by Martijn van Beurden | [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/) |
| `testdata/sacd-2064.iso.gz` and `testdata/stereo-dst.dff` | `dst-stereo-5ch-2064.iso` in the [scarletbook-rs corpus at v0.6.1](https://github.com/aclater/scarletbook-rs/tree/v0.6.1/corpus) | [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/) |
| `testdata/wma-pro-*.wma`, `testdata/wma-lossless-*.wma`, `testdata/wma-voice-*.wma`, and `testdata/wma-standard-reservoir.wma` | [WaxFlow at 689f5a78b526cf996a783dae16ff93848e9cf969](https://github.com/ColeSpringer/WaxFlow/tree/689f5a78b526cf996a783dae16ff93848e9cf969) | MIT, copyright notice below |
| `internal/test/sequencer/baseline-effects/testdata`: `k0w-rsnd.mod`, `tgm-tiny_fm.xm`, `rm-hip_-_ohne_titel.s3m`, `dmcjingl.it` | [The Mod Archive](https://modarchive.org/) downloads 168066, 209771, 202228, and 39653, by k0wax, The Goofy-Mouse, RepellantMold and vf_hip, and DrMcCoy | [CC0 1.0](https://creativecommons.org/publicdomain/zero/1.0/), as listed by the archive |
| `internal/dolby/testdata`: `tones-7.1-additive.eac3`, `tones-7.1-replacement.eac3`, `tones-7.1-replacement.s16le` | Generated with [oxideav-ac3 at d6cf66663135119cf5f2da9604d5fee3909b86c4](https://github.com/OxideAV/oxideav-ac3/tree/d6cf66663135119cf5f2da9604d5fee3909b86c4), which is MIT licensed. The files are tool output and carry no upstream code. | None required |
| `media/sequencer/sid/testdata`: `Advanced.sid`, `Supernova.sid` (DRAX, 1993), `Brubaker_intro.sid`, `Guldkornekspressen_Jingles.sid`, `Maduplec3.sid`, `Ninjackie.sid` (JCH, 1990 to 1992) | [High Voltage SID Collection](https://hvsc.c64.org/) release 85, `MUSICIANS/D/DRAX` and `MUSICIANS/J/JCH` | None stated; distributed by HVSC as freeware |
| `testdata/heavy/sst6502`: `00.bin` to `ff.bin` (converted) | `6502/v1` of [SingleStepTests 65x02 at 2f6980a2d95757486c7bee24355c360e40e2a224](https://github.com/SingleStepTests/65x02/tree/2f6980a2d95757486c7bee24355c360e40e2a224/6502/v1) | MIT, copyright notice below |

The WaxFlow fixtures carry this copyright notice. The MIT text is at the end of this file.

```text
Copyright (c) 2026 Cole Springer
```

The SingleStepTests fixtures carry this copyright notice. The MIT text is at the end of this file.

```text
Copyright (c) 2024 Thomas Harte et al
```

## License texts

Each text applies to the entries that name it. Where a text differs between projects only in the copyright line, the entry above gives the copyright line.

### MIT

```text
MIT License

Copyright (c) <year> <copyright holders, see the entry>

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### BSD-2-Clause (dsd2pcm)

```text
Copyright 2009, 2011 Sebastian Gesemann. All rights reserved.

Redistribution and use in source and binary forms, with or without modification, are
permitted provided that the following conditions are met:

   1. Redistributions of source code must retain the above copyright notice, this list of
      conditions and the following disclaimer.

   2. Redistributions in binary form must reproduce the above copyright notice, this list
      of conditions and the following disclaimer in the documentation and/or other materials
      provided with the distribution.

THIS SOFTWARE IS PROVIDED BY SEBASTIAN GESEMANN ''AS IS'' AND ANY EXPRESS OR IMPLIED
WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL SEBASTIAN GESEMANN OR
CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON
ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF
ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

The views and conclusions contained in the software and documentation are those of the
authors and should not be interpreted as representing official policies, either expressed
or implied, of Sebastian Gesemann.

Additions (c) Adrian Smith, 2013 under the same license terms.
```

### BSD-2-Clause (NetBSD)

```text
Copyright (c) 1998, 2008 The NetBSD Foundation, Inc.
All rights reserved.

This code is derived from software contributed to The NetBSD Foundation
by Lennart Augustsson (augustss@NetBSD.org).

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions
are met:
1. Redistributions of source code must retain the above copyright
   notice, this list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright
   notice, this list of conditions and the following disclaimer in the
   documentation and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE NETBSD FOUNDATION, INC. AND CONTRIBUTORS
``AS IS'' AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED
TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR
PURPOSE ARE DISCLAIMED.  IN NO EVENT SHALL THE FOUNDATION OR CONTRIBUTORS
BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
POSSIBILITY OF SUCH DAMAGE.
```

### BSD-3-Clause (Freedoom)

```text
Copyright © 2001-2024
Contributors to the Freedoom project.  All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

  * Redistributions of source code must retain the above copyright
    notice, this list of conditions and the following disclaimer.
  * Redistributions in binary form must reproduce the above copyright
    notice, this list of conditions and the following disclaimer in the
    documentation and/or other materials provided with the distribution.
  * Neither the name of the Freedoom project nor the names of its
    contributors may be used to endorse or promote products derived from
    this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS “AS
IS” AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED
TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A
PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER
OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

For a list of contributors to the Freedoom project, see the file
CREDITS.
```

### BSD-3-Clause (st3play, WavPack)

The st3play files carry this text. The WavPack file differs only in how it formats the bullet list.

```text
BSD 3-Clause License

Copyright (c) <years>, <copyright holders, see the entry>
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its
   contributors may be used to endorse or promote products derived from
   this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### BSD-3-Clause (OpenMPT)

```text
Copyright (c) 2004-2026, OpenMPT Project Developers and Contributors
Copyright (c) 1997-2003, Olivier Lapicque
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:
    * Redistributions of source code must retain the above copyright
      notice, this list of conditions and the following disclaimer.
    * Redistributions in binary form must reproduce the above copyright
      notice, this list of conditions and the following disclaimer in the
      documentation and/or other materials provided with the distribution.
    * Neither the name of the OpenMPT project nor the
      names of its contributors may be used to endorse or promote products
      derived from this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### Apache-2.0

```text
Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship. For the purposes
      of this License, Derivative Works shall not include works that remain
      separable from, or merely link (or bind by name) to the interfaces of,
      the Work and Derivative Works thereof.

      "Contribution" shall mean any work of authorship, including
      the original version of the Work and any modifications or additions
      to that Work or Derivative Works thereof, that is intentionally
      submitted to Licensor for inclusion in the Work by the copyright owner
      or by an individual or Legal Entity authorized to submit on behalf of
      the copyright owner. For the purposes of this definition, "submitted"
      means any form of electronic, verbal, or written communication sent
      to the Licensor or its representatives, including but not limited to
      communication on electronic mailing lists, source code control systems,
      and issue tracking systems that are managed by, or on behalf of, the
      Licensor for the purpose of discussing and improving the Work, but
      excluding communication that is conspicuously marked or otherwise
      designated in writing by the copyright owner as "Not a Contribution."

      "Contributor" shall mean Licensor and any individual or Legal Entity
      on behalf of whom a Contribution has been received by Licensor and
      subsequently incorporated within the Work.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work,
      where such license applies only to those patent claims licensable
      by such Contributor that are necessarily infringed by their
      Contribution(s) alone or by combination of their Contribution(s)
      with the Work to which such Contribution(s) was submitted. If You
      institute patent litigation against any entity (including a
      cross-claim or counterclaim in a lawsuit) alleging that the Work
      or a Contribution incorporated within the Work constitutes direct
      or contributory patent infringement, then any patent licenses
      granted to You under this License for that Work shall terminate
      as of the date such litigation is filed.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work,
          excluding those notices that do not pertain to any part of
          the Derivative Works; and

      (d) If the Work includes a "NOTICE" text file as part of its
          distribution, then any Derivative Works that You distribute must
          include a readable copy of the attribution notices contained
          within such NOTICE file, excluding those notices that do not
          pertain to any part of the Derivative Works, in at least one
          of the following places: within a NOTICE text file distributed
          as part of the Derivative Works; within the Source form or
          documentation, if provided along with the Derivative Works; or,
          within a display generated by the Derivative Works, if and
          wherever such third-party notices normally appear. The contents
          of the NOTICE file are for informational purposes only and
          do not modify the License. You may add Your own attribution
          notices within Derivative Works that You distribute, alongside
          or as an addendum to the NOTICE text from the Work, provided
          that such additional attribution notices cannot be construed
          as modifying the License.

      You may add Your own copyright statement to Your modifications and
      may provide additional or different license terms and conditions
      for use, reproduction, or distribution of Your modifications, or
      for any such Derivative Works as a whole, provided Your use,
      reproduction, and distribution of the Work otherwise complies with
      the conditions stated in this License.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.
      Notwithstanding the above, nothing herein shall supersede or modify
      the terms of any separate license agreement you may have executed
      with Licensor regarding such Contributions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor,
      except as required for reasonable and customary use in describing the
      origin of the Work and reproducing the content of the NOTICE file.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE. You are solely responsible for determining the
      appropriateness of using or redistributing the Work and assume any
      risks associated with Your exercise of permissions under this License.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages, including any direct, indirect, special,
      incidental, or consequential damages of any character arising as a
      result of this License or out of the use or inability to use the
      Work (including but not limited to damages for loss of goodwill,
      work stoppage, computer failure or malfunction, or any and all
      other commercial damages or losses), even if such Contributor
      has been advised of the possibility of such damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility, not on behalf
      of any other Contributor, and only if You agree to indemnify,
      defend, and hold each Contributor harmless for any liability
      incurred by, or claims asserted against, such Contributor by reason
      of your accepting any such warranty or additional liability.

   END OF TERMS AND CONDITIONS

   APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "{}"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

   Copyright {yyyy} {name of copyright owner}

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
```

### CC0 1.0

[Creative Commons CC0 1.0 Universal](https://creativecommons.org/publicdomain/zero/1.0/legalcode)

### CC BY 4.0

[Creative Commons Attribution 4.0 International](https://creativecommons.org/licenses/by/4.0/legalcode)
