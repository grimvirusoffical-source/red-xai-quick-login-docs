import { Outlet, NavLink } from 'react-router-dom';
import { Rocket, LayoutDashboard, Boxes, KeyRound, Download, Settings, Network } from 'lucide-react';

const navItems = [
  { to: '/', label: 'Dashboard', icon: LayoutDashboard, end: true },
  { to: '/apps', label: 'My Apps', icon: Boxes, end: false },
  { to: '/api-keys', label: 'Quick API Keys', icon: KeyRound, end: false },
  { to: '/connections', label: 'Base44 + ChatGPT/Grok', icon: Network, end: false },
  { to: '/download', label: 'Download App', icon: Download, end: false },
];

export default function Layout() {
  return (
    <div className="min-h-screen flex bg-[#0b0b0f] text-neutral-100">
      {/* Sidebar */}
      <aside className="hidden md:flex w-60 shrink-0 flex-col border-r border-white/5 bg-[#0e0e14]">
        <div className="flex items-center gap-2.5 px-5 h-16 border-b border-white/5">
          <div className="grid place-items-center w-8 h-8 rounded-lg bg-gradient-to-br from-violet-500 to-fuchsia-500 shadow-lg shadow-fuchsia-500/20">
            <Rocket className="w-4 h-4 text-white" />
          </div>
          <div className="leading-tight">
            <div className="font-semibold tracking-tight text-[15px]">Quick Launch</div>
            <div className="text-[11px] text-neutral-500">Ship to every store</div>
          </div>
        </div>
        <nav className="flex-1 px-3 py-4 space-y-1">
          {navItems.map((item) => {
            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.end}
                className={({ isActive }) =>
                  `flex items-center gap-3 px-3 py-2 rounded-lg text-sm transition-colors ${
                    isActive
                      ? 'bg-white/10 text-white'
                      : 'text-neutral-400 hover:text-white hover:bg-white/5'
                  }`
                }
              >
                <Icon className="w-4 h-4" />
                {item.label}
              </NavLink>
            );
          })}
        </nav>
        <div className="px-5 py-4 border-t border-white/5">
          <div className="flex items-center gap-2 text-xs text-neutral-500">
            <Settings className="w-3.5 h-3.5" />
            Settings
          </div>
        </div>
      </aside>

      {/* Main */}
      <div className="flex-1 flex flex-col min-w-0">
        {/* Mobile header nav */}
        <header className="flex md:hidden items-center justify-between px-4 h-14 border-b border-white/5 bg-[#0e0e14] overflow-x-auto gap-2">
          <div className="flex items-center gap-2 shrink-0">
            <div className="grid place-items-center w-7 h-7 rounded-lg bg-gradient-to-br from-violet-500 to-fuchsia-500">
              <Rocket className="w-3.5 h-3.5 text-white" />
            </div>
            <span className="font-semibold text-sm">Quick Launch</span>
          </div>
          <nav className="flex items-center gap-1">
            {navItems.map((item) => {
              const Icon = item.icon;
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.end}
                  className={({ isActive }) =>
                    `inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs whitespace-nowrap ${
                      isActive ? 'bg-white/10 text-white' : 'text-neutral-400'
                    }`
                  }
                >
                  <Icon className="w-3.5 h-3.5" />
                  {item.label}
                </NavLink>
              );
            })}
          </nav>
        </header>
        <main className="flex-1 overflow-y-auto">
          <Outlet />
        </main>
      </div>
    </div>
  );
}