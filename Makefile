.PHONY: build dev-backend dev-web typecheck clean

build:
	cd web && npm install && npm run build
	go build -ldflags "-X main.version=$$(git describe --tags --always)" -o bin/termote ./cmd/termote

dev-backend:
	go run ./cmd/termote

dev-web:
	cd web && npm run dev

typecheck:
	go vet ./...
	@bad=$$(gofmt -l .); if [ -n "$$bad" ]; then echo "需要 gofmt 的文件:"; echo "$$bad"; exit 1; fi
	cd web && npx vue-tsc --noEmit

clean:
	rm -rf web/dist bin
	mkdir -p web/dist && touch web/dist/.placeholder
