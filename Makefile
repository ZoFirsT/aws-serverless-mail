# Run `make help` to list targets. Each target mirrors a CI job.
GOLANGCI_LINT_VERSION := v2.16.0
CI_ALERT_EMAIL        := ci@example.com

.PHONY: ddb-local e2e help install test lint build backend-test backend-lint infra-test infra-lint infra-synth web-test web-lint web-build

help: ## List targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

install: ## Install Node dependencies for infra and web
	cd infra && npm ci
	cd web && npm ci

test: backend-test infra-test web-test ## Run every test suite

lint: backend-lint infra-lint web-lint ## Run every linter and type-check

build: infra-synth ## Build the web app, then synthesize CDK

backend-test: ## Go tests with race detector and coverage (store tests need DYNAMODB_ENDPOINT, see ddb-local)
	cd backend && go test -race -cover ./...

ddb-local: ## Start DynamoDB Local on :8000, then: export DYNAMODB_ENDPOINT=http://localhost:8000
	docker run -d --rm --name aws-serverless-mail-ddb -p 127.0.0.1:8000:8000 amazon/dynamodb-local -jar DynamoDBLocal.jar -inMemory

e2e: ## Browser E2E tests on the whole local stack (needs DynamoDB Local, see ddb-local; first run: cd web && npx playwright install chromium)
	cd web && DYNAMODB_ENDPOINT=$${DYNAMODB_ENDPOINT:-http://localhost:8000} npx playwright test

backend-lint: ## go vet + golangci-lint
	cd backend && go vet ./... && go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

infra-test: ## CDK assertion tests
	cd infra && npm test

infra-lint: ## TypeScript type-check for infra
	cd infra && npm run typecheck

infra-synth: web-build ## Synthesize CloudFormation templates (MailWeb uploads web/dist; no AWS credentials needed)
	cd infra && npx cdk synth --quiet --no-notices -c alertEmail=$(CI_ALERT_EMAIL)

web-test: ## Vitest + Testing Library
	cd web && npm test

web-lint: ## oxlint + type-check for web
	cd web && npm run lint && npm run typecheck

web-build: ## Production build of the web app
	cd web && npm run build
