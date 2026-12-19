# Vendored assets

All files below were downloaded on 2026-12-18, checked for type (woff2 files
start with `wOF2`; JS, CSS and license files are plain text) and copied in
unchanged. They are embedded in the binary; nothing is fetched at runtime.

| File | Source URL | Version | License | sha256 |
|---|---|---|---|---|
| `fonts/cinzel-latin-600-normal.woff2` | https://unpkg.com/@fontsource/cinzel@5.3.1/files/cinzel-latin-600-normal.woff2 | @fontsource/cinzel 5.3.1 | SIL OFL 1.1 (`fonts/OFL-Cinzel.txt`) | `61efc27ceb7d08bb841652fa8979c0b6833b92548b7f9544c07968a6c02f28e4` |
| `fonts/jetbrains-mono-latin-400-normal.woff2` | https://unpkg.com/@fontsource/jetbrains-mono@5.3.1/files/jetbrains-mono-latin-400-normal.woff2 | @fontsource/jetbrains-mono 5.3.1 | SIL OFL 1.1 (`fonts/OFL-JetBrainsMono.txt`) | `14425ba9c695763c1547f48a206b7aa60350a33ae23de09f0407877f3fcd89eb` |
| `fonts/jetbrains-mono-latin-700-normal.woff2` | https://unpkg.com/@fontsource/jetbrains-mono@5.3.1/files/jetbrains-mono-latin-700-normal.woff2 | @fontsource/jetbrains-mono 5.3.1 | SIL OFL 1.1 (`fonts/OFL-JetBrainsMono.txt`) | `d0d4e818808f2a0ba39b2b09d1989366f63494e295f003c7ef436697378507e8` |
| `fonts/OFL-Cinzel.txt` | https://raw.githubusercontent.com/NDISCOVER/Cinzel/master/OFL.txt | repo commit `dd598495b0fb2ad84270d5cc75d642d2f1e8eabf` | SIL OFL 1.1 text | `a46624198eeb4c2e442c38b0ff3bd8f52caeefd76675c36f410e2fb69014a239` |
| `fonts/OFL-JetBrainsMono.txt` | https://raw.githubusercontent.com/JetBrains/JetBrainsMono/master/OFL.txt | repo commit `19371302b95d218af43299bce79ddbddd0bc364d` | SIL OFL 1.1 text | `a76abf002c49097d146e86740a3105a5d00450b1592e820a1109a8c5680cd697` |
| `uplot.iife.min.js` | https://unpkg.com/uplot@1.6.32/dist/uPlot.iife.min.js | uPlot 1.6.32 | MIT (below) | `19c8d4c6ad88929a79f4ae49d6f7161566dfd0ba3d15cc495e974f787eb78f1f` |
| `uplot.min.css` | https://unpkg.com/uplot@1.6.32/dist/uPlot.min.css | uPlot 1.6.32 | MIT (below) | `df630c6a8d6f8eeaff264b50f73ce5b114f646ffd9a0bb74f049b0a00135fa04` |
| `htmx.min.js` | htmx.org npm package | htmx 2.0.11 | 0BSD | (vendored in Plan 1) |

The "@5" and "@1.6" ranges in the plan resolved to the exact versions above
(unpkg redirect). The OFL commit is the repository HEAD at download time.

## uPlot license

Text from https://unpkg.com/uplot@1.6.32/LICENSE:

```
The MIT License (MIT)

Copyright (c) 2022 Leon Sorokin

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
```
