import { Link } from 'react-router'
import { Icon, type IconName } from './Icon'

const TABS: { to: string; label: string; icon: IconName; owns: (path: string) => boolean }[] = [
  { to: '/', label: 'Chats', icon: 'chats', owns: (p) => p === '/' || p.startsWith('/archived') || p.startsWith('/reminders') },
  { to: '/channels', label: 'Channels', icon: 'megaphone', owns: (p) => p.startsWith('/channels') },
  { to: '/communities', label: 'Communities', icon: 'communities', owns: (p) => p.startsWith('/communities') },
  { to: '/calls', label: 'Calls', icon: 'calls', owns: (p) => p.startsWith('/calls') },
  { to: '/settings', label: 'Settings', icon: 'settings', owns: (p) => p.startsWith('/settings') },
]

/** `pathname` is the list's own path: an open chat leaves the tab it was opened from marked. */
export function TabBar({ pathname }: { pathname: string }) {
  return (
    <nav className="tabs" aria-label="Main">
      {TABS.map((tab) => (
        <Link key={tab.to} to={tab.to} className="tab" aria-current={tab.owns(pathname) ? 'page' : undefined}>
          <Icon name={tab.icon} size={24} />
          <span>{tab.label}</span>
        </Link>
      ))}
    </nav>
  )
}
