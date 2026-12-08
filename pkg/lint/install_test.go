package lint

import (
	"testing"

	"github.com/omerozkilic/cacheblame/pkg/dockerfile"
)

func TestFindInstall(t *testing.T) {
	tests := []struct {
		cmd       string
		heredocs  []string
		ok        bool
		ecosystem string
		command   string
		segments  int
	}{
		// npm
		{cmd: "npm ci", ok: true, ecosystem: "npm", command: "npm ci", segments: 1},
		{cmd: "npm ci --omit=dev", ok: true, ecosystem: "npm", command: "npm ci --omit=dev", segments: 1},
		{cmd: "npm install", ok: true, ecosystem: "npm", command: "npm install", segments: 1},
		{cmd: "npm i --no-audit", ok: true, ecosystem: "npm", command: "npm i --no-audit", segments: 1},
		{cmd: "npm install express", segments: 1},
		{cmd: "npm run build", segments: 1},
		{cmd: "npm test", segments: 1},
		// yarn
		{cmd: "yarn", ok: true, ecosystem: "yarn", command: "yarn", segments: 1},
		{cmd: "yarn --frozen-lockfile", ok: true, ecosystem: "yarn", command: "yarn --frozen-lockfile", segments: 1},
		{cmd: "yarn install --immutable", ok: true, ecosystem: "yarn", command: "yarn install --immutable", segments: 1},
		{cmd: "yarn build", segments: 1},
		{cmd: "yarn add react", segments: 1},
		// pnpm
		{cmd: "pnpm install --frozen-lockfile", ok: true, ecosystem: "pnpm", command: "pnpm install --frozen-lockfile", segments: 1},
		{cmd: "pnpm i", ok: true, ecosystem: "pnpm", command: "pnpm i", segments: 1},
		{cmd: "pnpm install lodash", segments: 1},
		{cmd: "pnpm build", segments: 1},
		// pip
		{cmd: "pip install -r requirements.txt", ok: true, ecosystem: "pip", command: "pip install -r requirements.txt", segments: 1},
		{cmd: "pip3 install --no-cache-dir --requirement reqs/prod.txt", ok: true, ecosystem: "pip", command: "pip3 install --no-cache-dir --requirement reqs/prod.txt", segments: 1},
		{cmd: "python -m pip install -r requirements.txt", ok: true, ecosystem: "pip", command: "python -m pip install -r requirements.txt", segments: 1},
		{cmd: "python3 -m pip install --requirement=requirements.txt", ok: true, ecosystem: "pip", command: "python3 -m pip install --requirement=requirements.txt", segments: 1},
		{cmd: "pip install flask", segments: 1},
		{cmd: "pip install .", segments: 1},
		// poetry, uv, pipenv
		{cmd: "poetry install --no-root", ok: true, ecosystem: "poetry", command: "poetry install --no-root", segments: 1},
		{cmd: "poetry build", segments: 1},
		{cmd: "uv sync --frozen", ok: true, ecosystem: "uv", command: "uv sync --frozen", segments: 1},
		{cmd: "uv run app.py", segments: 1},
		{cmd: "pipenv install --deploy --system", ok: true, ecosystem: "pipenv", command: "pipenv install --deploy --system", segments: 1},
		{cmd: "pipenv install requests", segments: 1},
		// go
		{cmd: "go mod download", ok: true, ecosystem: "go", command: "go mod download", segments: 1},
		{cmd: "go build -o /out/app .", segments: 1},
		{cmd: "go mod tidy", segments: 1},
		// others
		{cmd: "bundle install --jobs 4", ok: true, ecosystem: "bundler", command: "bundle install --jobs 4", segments: 1},
		{cmd: "bundle exec rake", segments: 1},
		{cmd: "composer install --no-dev", ok: true, ecosystem: "composer", command: "composer install --no-dev", segments: 1},
		{cmd: "composer require foo/bar", segments: 1},
		{cmd: "cargo fetch", ok: true, ecosystem: "cargo", command: "cargo fetch", segments: 1},
		{cmd: "cargo build --release", segments: 1},
		{cmd: "mvn -B dependency:go-offline", ok: true, ecosystem: "maven", command: "mvn -B dependency:go-offline", segments: 1},
		{cmd: "./mvnw dependency:resolve", ok: true, ecosystem: "maven", command: "./mvnw dependency:resolve", segments: 1},
		{cmd: "mvn package", segments: 1},
		{cmd: "gradle dependencies --no-daemon", ok: true, ecosystem: "gradle", command: "gradle dependencies --no-daemon", segments: 1},
		{cmd: "./gradlew dependencies", ok: true, ecosystem: "gradle", command: "./gradlew dependencies", segments: 1},
		{cmd: "./gradlew build", segments: 1},
		{cmd: "dotnet restore", ok: true, ecosystem: "dotnet", command: "dotnet restore", segments: 1},
		{cmd: "dotnet publish -c Release", segments: 1},
		{cmd: "mix deps.get --only prod", ok: true, ecosystem: "mix", command: "mix deps.get --only prod", segments: 1},
		{cmd: "mix compile", segments: 1},
		// segments, assignments, quoting
		{cmd: "npm ci && npm run build", ok: true, ecosystem: "npm", command: "npm ci", segments: 2},
		{cmd: "apt-get update; apt-get install -y git || true | cat", segments: 4},
		{cmd: "CI=true NODE_ENV=production npm ci", ok: true, ecosystem: "npm", command: "npm ci", segments: 1},
		{cmd: "'npm' \"ci\"", ok: true, ecosystem: "npm", command: "npm ci", segments: 1},
		{cmd: "echo 'npm ci'", segments: 1},
		{cmd: "yarn build && yarn test", segments: 2},
		// heredocs
		{cmd: "<<EOF", heredocs: []string{"npm ci\n"}, ok: true, ecosystem: "npm", command: "npm ci", segments: 1},
		{cmd: "<<EOF", heredocs: []string{"set -e\ngo mod download\ngo build ./...\n"}, ok: true, ecosystem: "go", command: "go mod download", segments: 3},
	}
	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			inst, segments, ok := findInstall(&dockerfile.Run{Command: tt.cmd, Heredocs: tt.heredocs}, '\\')
			if ok != tt.ok || segments != tt.segments {
				t.Fatalf("ok, segments = %v, %d, want %v, %d", ok, segments, tt.ok, tt.segments)
			}
			if want := (install{Ecosystem: tt.ecosystem, Command: tt.command}); ok && inst != want {
				t.Errorf("install = %+v, want %+v", inst, want)
			}
		})
	}
}

func TestFindInstallHeredocFromParser(t *testing.T) {
	f := parse(t, "# syntax=docker/dockerfile:1\nFROM node:24\nRUN <<EOF\nnpm ci\nEOF\n")
	run := f.Stages[0].Instructions[0].Run
	inst, segments, ok := findInstall(run, f.Escape)
	if !ok || segments != 1 || inst != (install{Ecosystem: "npm", Command: "npm ci"}) {
		t.Errorf("findInstall(%+v) = %+v, %d, %v", run, inst, segments, ok)
	}
}
