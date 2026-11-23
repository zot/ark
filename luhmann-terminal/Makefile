# CRC: crc-CLI.md | R4018
.PHONY: build test clean watch FORCE

# xterm's stylesheet rides in the bundle as text and is injected on load
# (R3160), so a page needs one <script> and no stylesheet link.
ESBUILD_FLAGS := --bundle --format=esm --sourcemap --loader:.css=text

# R4018: each dist/ bundle is a file target, rebuilt only when an input it read
# last time changed. esbuild's metafile lists those inputs; esbuild-deps.js turns
# it into .deps/NAME.d (outside dist/, so the cache never ships it). With no
# .d yet, FORCE rebuilds, since nothing records what the bundle read.
build: dist/luhmann-terminal-element.js
FORCE:

dist/luhmann-terminal-element.js: node_modules $(if $(wildcard .deps/luhmann-terminal-element.d),,FORCE)
	@mkdir -p .deps
	npx esbuild src/luhmann-terminal-element.ts --outfile=$@ $(ESBUILD_FLAGS) --metafile=.deps/luhmann-terminal-element.json
	node ../scripts/esbuild-deps.js .deps/luhmann-terminal-element.json $@ > .deps/luhmann-terminal-element.d.tmp && mv .deps/luhmann-terminal-element.d.tmp .deps/luhmann-terminal-element.d

-include .deps/luhmann-terminal-element.d

# The pure core's rules (crc-PtyProtocol.md). Node strips the types natively —
# no runner, no dependency.
test: node_modules
	node --test src/pty-protocol.test.ts

watch: node_modules
	npx esbuild src/luhmann-terminal-element.ts --outfile=dist/luhmann-terminal-element.js $(ESBUILD_FLAGS) --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules .deps
