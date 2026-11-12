.PHONY: build test clean watch

build: node_modules
	npx esbuild src/ark-search-element.ts --bundle --outfile=dist/ark-search-element.js --format=esm --sourcemap

test: node_modules
	node --test src/mode-menu.test.ts src/link-batch.test.ts

watch: node_modules
	npx esbuild src/ark-search-element.ts --bundle --outfile=dist/ark-search-element.js --format=esm --sourcemap --watch

node_modules: package.json
	npm install
	@touch node_modules

clean:
	rm -rf dist node_modules
