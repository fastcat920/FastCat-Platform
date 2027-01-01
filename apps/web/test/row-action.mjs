import assert from 'node:assert/strict'

// Rows can have different actions for each record, permission or workflow state.
export async function chooseAction(row, name) {
  await row.waitFor()
  const menu = row.locator('.optionList, .row-menu')
  const target = row.getByRole('button', { name, exact: typeof name === 'string' })
  const trigger = row.getByRole('button', { name: '操作', exact: true })
  if (await menu.count()) {
    assert.ok((await menu.locator('button, a[href]').count()) > 2, 'a short list was collapsed')
    await trigger.click()
  } else {
    assert.equal(await trigger.count(), 0)
    const count = await row.locator('.rowButtons button, .direct-actions button').count()
    assert.ok(count === 1 || count === 2, 'expected one or two direct actions')
  }
  await target.click()
}
