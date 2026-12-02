# Reference versions the fixtures in testdata/ were recorded from.
# Bump a tag, re-run the matching export.sh and review the testdata diff.
MSW_REPO=https://github.com/mswjs/msw.git
MSW_TAG=v3.0.8
MSW_URL_REPO=https://github.com/mswjs/url.git
MSW_URL_TAG=v0.1.3 # the @msw/url version msw $MSW_TAG resolves in its lockfile
PRISM_REPO=https://github.com/stoplightio/prism.git
PRISM_TAG=v5.16.0
JSF_REPO=https://github.com/json-schema-faker/json-schema-faker.git
JSF_TAG=v0.5.8 # the json-schema-faker prism-http $PRISM_TAG pins; its test suite feeds jsf.mjs
MSW_DATA_REPO=https://github.com/mswjs/data.git
MSW_DATA_TAG=v1.1.9 # @msw/data; its lockfile pins mutative 1.3.0 and zod 4
OAUTH2_MOCK_SERVER_REPO=https://github.com/axa-group/oauth2-mock-server.git
OAUTH2_MOCK_SERVER_TAG=v9.3.0 # its lockfile pins jose 6.2.12 and basic-auth 3.0.0
STRIPE_MOCK_REPO=https://github.com/stripe/stripe-mock.git
STRIPE_MOCK_TAG=v0.206.0 # spec3.json of API version 2026-09-30.endive
STRIPE_PYTHON_REPO=https://github.com/stripe/stripe-python.git
STRIPE_PYTHON_TAG=v16.0.0 # API version 2026-09-30.endive; its tests run against stripe-mock
OPENAI_PYTHON_REPO=https://github.com/openai/openai-python.git
OPENAI_PYTHON_TAG=v3.62.2 # api_reference/openapi.transformed.yml: the OpenAI preset's specification
PRISM_CLI_VERSION=5.16.0 # @stoplight/prism-cli from npm, for recordings against a whole document
OCTOKIT_FIXTURES_SERVER_VERSION=8.1.7 # npm; it pins @octokit/fixtures 23.1.1 (the GitHub preset's scenarios)
GOOGLE_DISCOVERY_TO_SWAGGER_COMMIT=289cd4b # github.com/APIs-guru/google-discovery-to-swagger master (OpenAPI 3.0; unreleased on npm)
GOOGLE_API_GO_CLIENT_VERSION=v0.317.0 # github.com/googleapis/google-api-go-client: the Discovery documents
OPENAPI_TO_POSTMAN_VERSION=6.4.5 # npm openapi-to-postmanv2 (Postman's OpenAPI importer); git tag v6.4.5 for its test data
POSTMAN_COLLECTION_VERSION=5.3.1 # npm postman-collection (Postman's Collection SDK); git tag v5.3.1 for its fixtures
SEEDRANDOM_VERSION=3.0.5 # npm seedrandom: the random sequence the openapi-to-postman recording seeds
MKCERT_VERSION=v1.4.4 # github.com/FiloSottile/mkcert: the HTTPS certificates (mock cert, mock/tlscert)
