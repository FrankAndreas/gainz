import { expect, test } from '@playwright/test';
import { FRONTEND, login } from './helpers';

// Themes (family-hub design 2026-11-28): the family look from family-hub-theme, with the person's theme from the hub
test('the page loads theme-init.js', async ({ request }) => {
    const response = await request.get(`${FRONTEND}/theme-init.js`);
    expect(response.status()).toBe(200);
    expect(response.headers()['content-type']).toContain('javascript');
    expect(await response.text()).toContain('family-theme');
});

test('the person theme is applied after login', async ({ page, request }) => {
    // A static file of the app's origin: '/' without a login goes on to the hub's login at once
    await page.goto('/theme-init.js');
    await page.evaluate(() => localStorage.removeItem('family-theme'));
    const errors = await login(page, request);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'aurora');
    // Applied from who is logged in (written to storage), not only from the last page load
    await expect.poll(() => page.evaluate(() => localStorage.getItem('family-theme'))).toBe('aurora');
    expect(errors).toEqual([]);
});

// The person's theme in the answer the page sees (light themes design 2026-11-29)
async function showTheme(page: import('@playwright/test').Page, theme: string, down = () => false) {
    await page.route('**/api/me', async route => {
        if (route.request().method() !== 'GET') return route.fallback();
        if (down()) return route.fulfill({ status: 503, json: { detail: { code: 'hub_unavailable' } } });
        const response = await route.fetch();
        await route.fulfill({ response, json: { ...(await response.json()), theme } });
    });
}

// On a white card a 1px border changing colour is hard to see: a focused field also gets a ring
test('a focused field shows a ring in the light themes', async ({ page, request }) => {
    await showTheme(page, 'light');
    await login(page, request);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    const field = page.getByLabel('Reps:');
    await field.focus();
    await expect.poll(() => field.evaluate(e => getComputedStyle(e).boxShadow)).toMatch(/rgb.*\dpx/);
});

// A short hub outage must not reset a person's look to the default (only a logout or no access does)
test('a hub outage keeps the theme', async ({ page, request }) => {
    let down = false;
    await showTheme(page, 'pastel', () => down);
    await login(page, request);
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'pastel');
    down = true;
    await page.reload();
    await expect(page.getByRole('button', { name: /Try again|Nochmals/ })).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'pastel');
});
