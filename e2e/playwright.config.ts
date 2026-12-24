import { defineConfig, devices } from '@playwright/test';
import path from 'node:path';

// The tests start their own family hub (the hub's Docker image, HUB_IMAGE: logins and people, Admin PIN 1111), backend (a
// fresh data folder in .tmp, never backend/data with the real workouts) and frontend on ports of their own, so a dev
// server on 8000/3000 is never touched. E2E_BACKEND_IMAGE: the backend's image to run (built from backend/ when unset).
// HUB_IMAGE: the hub's image (default ghcr.io/frankandreas/family-hub/backend:latest; `docker pull` it for a newer hub).
export const BACKEND = 'http://localhost:8100';
export const FRONTEND = 'http://localhost:3100';
export const HUB = 'http://localhost:8130';
const tmp = path.resolve(__dirname, '.tmp');
const data = path.join(tmp, 'data');
const hubData = path.join(tmp, 'hub');
const hubImage = process.env.HUB_IMAGE || 'ghcr.io/frankandreas/family-hub/backend:latest';
const hubContainer = 'fitness-e2e-hub';
const hubEnv: Record<string, string> = {
    DATABASE_URL: `sqlite:///${hubData}/hub.db`,
    DATA_DIR: hubData,
    INITIAL_ADMIN_PIN: '1111',
    DEFAULT_LANGUAGE: 'en',
    // Plain http in the tests: a Secure cookie would never come back
    COOKIE_INSECURE: '1',
};
const hubCommand = `docker rm -f ${hubContainer} >/dev/null 2>&1; rm -rf "${hubData}" && mkdir -p "${hubData}" && exec docker run --rm `
    + `--name ${hubContainer} --network host --user "$(id -u):$(id -g)" -v "${hubData}:${hubData}" `
    + Object.keys(hubEnv).map(name => `-e ${name} `).join('') + `${hubImage} serve --port 8130`;

const backendEnv: Record<string, string> = { HUB_URL: HUB, HUB_PUBLIC_URL: HUB, HUB_APP_KEY: 'fitness' };
// The backend runs in its image, on the host's network (it asks the hub at localhost), as the host's user
const backendContainer = 'fitness-e2e-backend';
const backendImage = process.env.E2E_BACKEND_IMAGE || 'fitness-e2e-backend';
const backendBuild = process.env.E2E_BACKEND_IMAGE ? '' : `docker build -q -t ${backendImage} -f backend/Dockerfile . >/dev/null && `;
const backendCommand = `docker rm -f ${backendContainer} >/dev/null 2>&1; rm -rf "${data}" && mkdir -p "${data}" && `
    + `${backendBuild}exec docker run --rm --name ${backendContainer} --network host --user "$(id -u):$(id -g)" `
    + `-v "${data}:/app/backend/data" ` + Object.keys(backendEnv).map(name => `-e ${name} `).join('')
    + `-e TZ=Europe/Zurich ${backendImage} serve --port 8100`;

export default defineConfig({
    testDir: './tests',
    // One backend and data folder for all tests
    workers: 1,
    retries: process.env.CI ? 1 : 0,
    reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
    use: {
        baseURL: FRONTEND,
        locale: 'en-US',
        timezoneId: 'Europe/Zurich',
        trace: 'retain-on-failure',
        screenshot: 'only-on-failure',
    },
    projects: [
        { name: 'desktop', use: { ...devices['Desktop Chrome'], viewport: { width: 1180, height: 820 } } },
        // The tracker is mostly used on a phone
        { name: 'phone', use: { ...devices['Pixel 7'] } },
    ],
    webServer: [
        {
            command: hubCommand,
            cwd: __dirname,
            url: `${HUB}/health`,
            env: hubEnv,
            gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
            reuseExistingServer: false,
            timeout: 120_000,
        },
        {
            command: backendCommand,
            cwd: path.resolve(__dirname, '..'),
            url: `${BACKEND}/health`,
            env: backendEnv,
            // docker passes the signal on, and --rm removes the container
            gracefulShutdown: { signal: 'SIGTERM' as const, timeout: 10_000 },
            reuseExistingServer: false,
            // The first run may have to build the image
            timeout: 600_000,
        },
        {
            // theme:copy as predev does: the page loads /theme-init.js first
            command: 'npm run theme:copy && npx vite --port 3100 --strictPort',
            cwd: path.resolve(__dirname, '..', 'frontend'),
            url: FRONTEND,
            // Vite forwards /api to the test backend, so the hub's cookie is the page's own (as with nginx)
            env: { API_PROXY: BACKEND },
            reuseExistingServer: false,
            timeout: 60_000,
        },
    ],
});
