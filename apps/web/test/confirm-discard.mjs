import assert from 'node:assert/strict'

// Explicitly test the discard prompt. Playwright dismisses unhandled confirmations.
export async function confirmDiscard(page, action, accept = true) {
  const decision = page.waitForEvent('dialog').then(async (dialog) => {
    const expected = dialog.type() === 'confirm' && dialog.message() === '有未保存的修改，确定放弃并关闭？'
    if (expected && accept) await dialog.accept()
    else await dialog.dismiss()
    assert.ok(expected, 'unexpected discard prompt: ' + dialog.message())
  })
  await Promise.all([decision, action()])
}
