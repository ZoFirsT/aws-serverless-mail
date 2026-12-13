import { execFileSync } from 'node:child_process';
import * as path from 'node:path';
import { DockerImage } from 'aws-cdk-lib';
import * as lambda from 'aws-cdk-lib/aws-lambda';

const BACKEND_DIR = path.join(__dirname, '..', '..', 'backend');
/** Used only when Go is not installed locally. */
const GO_IMAGE = 'public.ecr.aws/docker/library/golang:1.27';
const GO_BUILD_FLAGS = ['build', '-trimpath', '-ldflags=-s -w', '-tags', 'lambda.norpc'];
const GO_ENV = { GOOS: 'linux', GOARCH: 'arm64', CGO_ENABLED: '0' };

/**
 * Lambda code for backend/cmd/<command>, built as a static linux/arm64
 * `bootstrap` for the provided.al2023 runtime. Builds with the local Go
 * toolchain, falling back to Docker. Tests skip bundling with the
 * `aws:cdk:bundling-stacks` context.
 */
export function goLambdaCode(command: string): lambda.Code {
  const pkg = `./cmd/${command}`;
  return lambda.Code.fromAsset(BACKEND_DIR, {
    exclude: ['**/*_test.go', '**/testdata/**', 'bin/**', 'coverage.out'],
    bundling: {
      image: DockerImage.fromRegistry(GO_IMAGE),
      environment: GO_ENV,
      command: ['go', ...GO_BUILD_FLAGS, '-o', '/asset-output/bootstrap', pkg],
      local: {
        tryBundle(outputDir: string): boolean {
          try {
            execFileSync('go', [...GO_BUILD_FLAGS, '-o', path.join(outputDir, 'bootstrap'), pkg], {
              cwd: BACKEND_DIR,
              env: { ...process.env, ...GO_ENV },
              stdio: 'inherit',
            });
            return true;
          } catch {
            return false; // no local Go: fall back to the Docker image
          }
        },
      },
    },
  });
}
