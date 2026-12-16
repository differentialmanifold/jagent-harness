const { ipcRenderer } = require('electron') as typeof import('electron')

window.addEventListener('DOMContentLoaded', () => {
  const server = document.querySelector<HTMLInputElement>('#server')!
  const buttons = document.querySelectorAll('button')
  const feedback = document.querySelector('output')!
  const warning = document.querySelector('small')!
  function updateWarning() {
    warning.hidden = !/^http:\/\//i.test(server.value) || /^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(?:\/|#|$)/i.test(server.value)
  }
  ipcRenderer.on('server', (_event, origin: string) => {
    server.value = origin
    updateWarning()
  })
  server.addEventListener('input', updateWarning)
  ipcRenderer.on('status', (_event, { message, busy }) => {
    feedback.textContent = message
    feedback.classList.toggle('busy', busy)
    buttons.forEach(button => { button.disabled = busy })
    server.disabled = busy
  })
  document.querySelector('#login')!.addEventListener('submit', event => {
    event.preventDefault()
    ipcRenderer.send('sign-in', server.value.trim())
  })
})
