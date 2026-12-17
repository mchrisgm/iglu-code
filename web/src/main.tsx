import '@fontsource-variable/ibm-plex-sans'
import './styles/tokens.css'
import './styles/base.css'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Route, Routes } from 'react-router'
import { DesignSystem } from './pages/DesignSystem'
import { MockSignIn } from './pages/MockSignIn'
import { NotFound } from './pages/NotFound'
import { Profile } from './pages/Profile'
import { Dashboard, Shell } from './pages/Shell'
import { SignIn } from './pages/SignIn'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <BrowserRouter>
      <Routes>
        <Route path="/sign-in" element={<SignIn />} />
        <Route path="/mock/sign-in" element={<MockSignIn />} />
        <Route path="/design-system" element={<DesignSystem />} />
        <Route element={<Shell />}>
          <Route index element={<Dashboard />} />
          <Route path="profile" element={<Profile />} />
          <Route path="*" element={<NotFound />} />
        </Route>
      </Routes>
    </BrowserRouter>
  </StrictMode>,
)
