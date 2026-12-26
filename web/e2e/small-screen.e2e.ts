import { expect, type Locator, type Page } from '@playwright/test'
import { domain, signInToMail, superAdmin, test, user, welcomeTitle } from './session'

// #114: on a phone, half of a message's buttons were past the edge of the
// screen, with no way to reach them. jsdom has no layout to check this.

const SIZES = [
  { width: 320, height: 640 },
  { width: 375, height: 812 },
  { width: 768, height: 1024 },
  { width: 1024, height: 768 },
  { width: 1280, height: 800 },
  { width: 1440, height: 900 },
] as const

/** Runs check at each size, on the page as it is. */
async function atEachSize(page: Page, check: () => Promise<void>) {
  for (const size of SIZES) {
    await test.step(`${size.width} px`, async () => {
      await page.setViewportSize(size)
      await check()
      // Nothing sticks out sideways, so the page cannot slide left or right.
      expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0)
    })
  }
}

/** In view from edge to edge; toBeInViewport also counts what another element clips. */
async function expectWhole(...items: readonly Locator[]) {
  for (const item of items) {
    await expect(item).toBeInViewport({ ratio: 0.99 })
  }
}

/**
 * What is wider than its box in the mailbox. The page clips that (MailPage),
 * so it would not show as a sideways scroll, but the reader would miss it.
 * Text cut with an ellipsis is meant to be cut: its box hides the rest.
 */
async function expectNothingCut(page: Page) {
  const wide = () =>
    page.getByRole('main').evaluate((main) =>
      [main, ...main.querySelectorAll('*')]
        .filter((box) => box.clientWidth > 0 && box.scrollWidth > box.clientWidth + 1 && getComputedStyle(box).overflowX !== 'hidden')
        .map((box) => `${box.tagName} ${box.className}: ${box.scrollWidth} in ${box.clientWidth}`),
    )
  await expect.poll(wide).toEqual([])
}

test('every button of a message can be reached at any size', async ({ page }) => {
  await signInToMail(page, user)
  await expect(page.getByText(welcomeTitle)).toBeVisible()
  await atEachSize(page, () => expectNothingCut(page))
  await page.getByText(welcomeTitle).click()
  const buttons = page.getByRole('toolbar', { name: 'Message actions' }).getByRole('button')
  await expect(buttons).toHaveCount(9)

  await atEachSize(page, async () => {
    await expectWhole(...(await buttons.all()))
    await expectNothingCut(page)
  })
})

test('the top of the page fits at any size, with the longest bar there is', async ({ page }) => {
  await signInToMail(page, superAdmin)

  await atEachSize(page, () =>
    expectWhole(
      page.getByRole('link', { name: 'Admin' }),
      page.getByRole('button', { name: /^Account:/ }),
      page.getByRole('button', { name: 'New message' }),
    ),
  )
})

test('a message can be written and sent at any size', async ({ page }) => {
  await signInToMail(page, user)
  await page.getByRole('button', { name: 'New message' }).click()
  const drawer = page.getByRole('dialog', { name: 'New message' })

  await atEachSize(page, () => expectWhole(drawer.getByRole('button', { name: 'Send' }), drawer.getByLabel('Subject')))
})

test('the admin pages fit at any size, each table in its own box', async ({ page }) => {
  await signInToMail(page, superAdmin)
  await page.getByRole('link', { name: 'Admin' }).click()
  const name = page.getByRole('link', { name: domain, exact: true })
  const status = page.getByRole('row').filter({ has: name }).getByText('Active')

  await atEachSize(page, async () => {
    await expectWhole(name)
    // Beside it in a table, or under it on a narrow screen's card: never over it.
    await expect
      .poll(async () => {
        const a = (await name.boundingBox())!
        const b = (await status.boundingBox())!
        return a.x + a.width <= b.x || a.y + a.height <= b.y
      })
      .toBe(true)
  })

  await name.click()
  for (const tab of ['Overview', 'DNS records', 'Mailboxes', 'Aliases', 'Settings', 'Audit log']) {
    await page.getByRole('tab', { name: tab }).click()
    await atEachSize(page, async () => {
      const blade = page.getByRole('region', { name: domain, exact: true })
      // Polled: a message bar breaks its lines anew just after the size changes.
      await expect.poll(() => blade.evaluate((box) => box.scrollWidth - box.clientWidth), tab).toBeLessThanOrEqual(0)
    })
  }
})

test('a mailbox can be deleted, or kept, at any size', async ({ page }) => {
  await signInToMail(page, superAdmin)
  await page.goto(`/admin/domains/${domain}/users`)
  await page.getByRole('button', { name: `More actions for ${user}` }).click()
  await page.getByRole('menuitem', { name: 'Delete mailbox' }).click()
  const dialog = page.getByRole('alertdialog')

  await atEachSize(page, async () => {
    await expectWhole(dialog.getByRole('button', { name: 'Cancel' }), dialog.getByRole('button', { name: 'Delete mailbox' }))
    // The rest scrolls inside the dialog, never sideways.
    const content = dialog.locator('.fui-DialogContent')
    await expect.poll(() => content.evaluate((box) => box.scrollWidth - box.clientWidth)).toBeLessThanOrEqual(0)
    await dialog.getByRole('textbox').scrollIntoViewIfNeeded()
    await expect(dialog.getByRole('textbox')).toBeInViewport()
  })
})

test('on a phone the folders open over the mail and close once one is chosen', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 })
  await signInToMail(page, user)
  const folders = page.getByRole('navigation', { name: 'Folders' })
  await expect(folders).toBeHidden()

  await page.getByRole('button', { name: 'Folders' }).click()
  await folders.getByRole('link', { name: /^Archive/ }).click()

  await expect(folders).toBeHidden()
  await expect(page.getByRole('heading', { name: 'Archive' })).toBeVisible()
})

test('turning the screen while writing leaves the writer where they were', async ({ page }) => {
  await signInToMail(page, user)
  await page.getByRole('button', { name: 'New message' }).click()
  const to = page.getByRole('dialog', { name: 'New message' }).getByLabel('To', { exact: true })
  await expect(to).toBeFocused()

  for (const width of [375, 1280, 375]) {
    await page.setViewportSize({ width, height: 812 })
    // The bar is behind the open message, so it is found by its id, not its role.
    await expect(page.locator('#folders-button')).toHaveAttribute('aria-expanded', String(width > 900))
    await expect(to).toBeFocused()
  }
})

test('the rows stay where they are when the first one is ticked', async ({ page }) => {
  await signInToMail(page, user)
  const row = page.getByRole('listitem').filter({ hasText: welcomeTitle })
  const before = (await row.boundingBox())!.y

  await row.getByRole('checkbox').check()

  await expect(page.getByText('1 selected', { exact: true }).first()).toBeVisible()
  expect((await row.boundingBox())!.y).toBe(before)
})

test('the folder list keeps its width when a message opens', async ({ page }) => {
  await signInToMail(page, user)
  const folders = page.getByRole('navigation', { name: 'Folders' })
  const before = (await folders.boundingBox())!.width

  await page.getByText(welcomeTitle).click()
  await expect(page.getByRole('toolbar', { name: 'Message actions' })).toBeVisible()

  expect((await folders.boundingBox())!.width).toBeCloseTo(before, 1)
})

/** What scrolls or is cut sideways in the page below the top bar: nothing should, on a phone or a tablet. */
async function sideways(page: Page): Promise<string[]> {
  return page.evaluate(() =>
    [...document.querySelectorAll('main, main *, [role="dialog"] *, [role="alertdialog"] *')]
      .filter((box) => {
        const style = getComputedStyle(box)
        // Text cut with an ellipsis is meant to be cut, and a field scrolls its own text.
        if (box.clientWidth <= 1 || style.textOverflow === 'ellipsis' || box.matches('input, textarea, select')) return false
        return box.scrollWidth > box.clientWidth + 1 && (style.overflowX === 'auto' || style.overflowX === 'scroll')
      })
      .map((box) => `${box.tagName} ${box.className}: ${box.scrollWidth} in ${box.clientWidth}`),
  )
}

const HANDHELD = [
  { width: 320, height: 640 },
  { width: 390, height: 844 },
  { width: 768, height: 1024 },
] as const

test('the settings and admin pages never slide sideways on a phone or a tablet', async ({ page }) => {
  // Fourteen pages, each loaded afresh, take longer than one test is usually given on CI.
  test.slow()
  await signInToMail(page, superAdmin)
  const settings = ['', '/identity', '/vacation', '/forwarding', '/notifications', '/security', '/preferences'].map((path) => `/settings${path}`)
  const admin = ['', '/users', '/aliases', '/dns', '/settings', '/audit'].map((path) => `/admin/domains/${domain}${path}`)
  for (const path of [...settings, '/admin', ...admin]) {
    // Opened as a phone: at /settings it shows the list, which a wide screen never does.
    await page.setViewportSize(HANDHELD[0])
    await page.goto(path)
    // The list of settings has no heading of its own on a phone: it is a navigation.
    await expect(page.getByRole('main').getByRole('heading').or(page.getByRole('navigation', { name: 'Settings' })).first()).toBeVisible()
    for (const size of HANDHELD) {
      await page.setViewportSize(size)
      await expect.poll(() => sideways(page), `${path} at ${size.width} px`).toEqual([])
      expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), path).toBeLessThanOrEqual(0)
    }
  }
})

test('on a phone a dialog fits, and its fields are large enough not to make iOS zoom', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  await signInToMail(page, superAdmin)
  await page.goto(`/admin/domains/${domain}/users`)
  await page.getByRole('button', { name: 'Add mailbox' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add mailbox' })
  await expect(dialog).toBeVisible()

  await expect.poll(() => sideways(page)).toEqual([])
  const sizes = await dialog.locator('input, select').evaluateAll((fields) => fields.map((field) => parseFloat(getComputedStyle(field).fontSize)))
  expect(Math.min(...sizes)).toBeGreaterThanOrEqual(16)
})
