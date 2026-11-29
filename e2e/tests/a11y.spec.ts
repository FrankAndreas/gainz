import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { login } from './helpers';

async function noViolations(page: Page, state: string) {
    const { violations } = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
    expect(violations.map(v => `${v.id}: ${v.nodes.map(n => n.target.join(' ')).join(', ')}`), state).toEqual([]);
}

// axe on the tracker, phone and desktop: a label, contrast or heading the styling breaks fails here. In every theme
// (light themes design 2026-11-29), with a set waiting to be logged and a logged workout (the week summary and records
// only show with data)
for (const theme of ['aurora', 'light', 'pastel']) test(`no accessibility violations (${theme})`, async ({ page, request }) => {
    await page.route('**/api/me', async route => {
        if (route.request().method() !== 'GET') return route.fallback();
        const response = await route.fetch();
        await route.fulfill({ response, json: { ...(await response.json()), theme } });
    });
    await login(page, request);
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
    await noViolations(page, 'start');
    // An error message, then a removed set with its undo (light themes minors)
    await page.getByRole('button', { name: 'Log Workout' }).click();
    await expect(page.getByText('Please select an exercise and add at least one set')).toBeVisible();
    await noViolations(page, 'an error message');
    await page.getByLabel('Exercise:').selectOption({ label: 'Squats' });
    await page.getByLabel('Reps:').fill('8');
    await page.getByRole('button', { name: 'Add Set' }).click();
    await page.getByRole('button', { name: 'Remove set' }).click();
    await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible();
    await noViolations(page, 'a removed set with its undo');
    await page.getByRole('button', { name: 'Undo' }).click();
    await expect(page.getByRole('heading', { name: 'Sets to log:' })).toBeVisible();
    await noViolations(page, 'a set to log');
    await page.getByRole('button', { name: 'Log Workout' }).click();
    await expect(page.getByRole('heading', { name: 'Week summary' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Personal records' })).toBeVisible();
    await noViolations(page, 'a logged workout');
});
