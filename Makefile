.PHONY: dev-deps server build vet test web web-build

-include .env
export

dev-deps:            ## start postgres + redis
	docker compose up -d --wait

server:              ## run API server (reads .env)
	go run ./cmd/server

build:
	go build -o bin/kubely-server ./cmd/server

vet:
	go vet ./...

test:
	go test ./...

web:                 ## run web dev server (proxies /api to :8080)
	cd web && pnpm dev

web-build:
	cd web && pnpm build

build-operator:
	go build -o bin/kubely-operator ./cmd/operator

install-crd:         ## install CRD + operator RBAC into current kube context
	kubectl apply -f config/crd/ -f config/operator/operator.yaml

run-operator:        ## run operator locally against current kube context
	go run ./cmd/operator --leader-elect=false
