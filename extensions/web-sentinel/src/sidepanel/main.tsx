import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import { XhrPickerWindow } from './XhrPickerWindow'
import './sidepanel.css'

const isXhrPickerMode = new URLSearchParams(window.location.search).get('mode') === 'xhr-picker'

const container = document.getElementById('root')
if (container) {
  createRoot(container).render(
    <StrictMode>
      {isXhrPickerMode ? <XhrPickerWindow /> : <App />}
    </StrictMode>,
  )
}
