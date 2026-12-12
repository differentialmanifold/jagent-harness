const { ipcRenderer } = require('electron') as typeof import('electron')

window.addEventListener('DOMContentLoaded', () => {
  const address = document.querySelector('input')!
  const button = document.querySelector('button')!
  const feedback = document.querySelector('output')!
  const warning = document.querySelector('small')!
  function updateWarning() {
    warning.hidden = !/^http:\/\//i.test(address.value) || /^http:\/\/(localhost|127\.0\.0\.1|\[::1\])(:\d+)?\/?$/i.test(address.value)
  }
  address.addEventListener('input', updateWarning)
  ipcRenderer.on('server', (_event, value) => {
    address.value = value
    updateWarning()
  })
  ipcRenderer.on('status', (_event, { message, busy }) => {
    feedback.textContent = message
    feedback.classList.toggle('busy', busy)
    button.disabled = address.disabled = busy
  })
  document.querySelector('form')!.addEventListener('submit', event => {
    event.preventDefault()
    ipcRenderer.send('choose-credential', address.value)
  })
})
