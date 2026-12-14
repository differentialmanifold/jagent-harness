const { ipcRenderer } = require('electron') as typeof import('electron')

window.addEventListener('DOMContentLoaded', () => {
  const link = document.querySelector<HTMLInputElement>('#link')!
  const buttons = document.querySelectorAll('button')
  const feedback = document.querySelector('output')!
  const warning = document.querySelector('small')!
  function updateWarning() {
    warning.hidden = !/^http:\/\//i.test(link.value) || /^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(?:\/|#|$)/i.test(link.value)
  }
  link.addEventListener('input', updateWarning)
  ipcRenderer.on('status', (_event, { message, busy }) => {
    feedback.textContent = message
    feedback.classList.toggle('busy', busy)
    buttons.forEach(button => { button.disabled = busy })
    link.disabled = busy
  })
  document.querySelector('#login')!.addEventListener('submit', event => {
    event.preventDefault()
    ipcRenderer.send('sign-in', link.value.trim())
    link.value = ''
  })
})
