.PHONY: build dev-backend dev-web typecheck clean

build:
	cd web && npm install && npm run build
	go build -o bin/termote ./cmd/termote

dev-backend:
	go run ./cmd/termote

dev-web:
	cd web && npm run dev

typecheck:
	go vet ./...
	cd web && npx vue-tsc --noEmit

clean:
	rm -rf web/dist bin
