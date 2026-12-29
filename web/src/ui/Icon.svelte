<script lang="ts" module>
  // Our own icons, drawn on a 20 by 20 grid.
  const shapes = {
    dashboard: 'M3 11a7 7 0 0 1 14 0M10 11l3-3.500M3.500 15h13',
    ports: 'M3 5h14v10H3zM6 12V8.500h2.500V12M11.500 12V8.500H14V12',
    devices: 'M2.500 4.500h11v8h-11zM6 15.500h3M14.500 8h3v7.500h-4V12.500',
    map: 'M3 5.500 7.500 4l5 1.500 4.500-1.500v10l-4.500 1.500-5-1.500-4.500 1.500zM7.500 4v11M12.500 5.500v11',
    vpn: 'M9 11l7.500-7.500M13.500 6.500 16 9M6.500 16.500a3.500 3.500 0 1 0 0-7 3.500 3.500 0 0 0 0 7',
    terminal: 'M3 4h14v12H3zM6 7.500 8.500 10 6 12.500M10.500 12.500H14',
    more: 'M4.500 10h.01M10 10h.01M15.500 10h.01',
    settings: 'M3 6h8M15 6h2M3 14h2M9 14h8M13 4v4M7 12v4',
    history: 'M3.500 10a6.500 6.500 0 1 0 2-4.700M3.500 3.500v3h3M10 6.500V10l2.500 1.500',
    alerts: 'M5 13.500V9a5 5 0 0 1 10 0v4.500l1.500 1.500h-13zM8.500 17a1.500 1.500 0 0 0 3 0',
    logout: 'M8 3.500H4v13h4M12.500 6.500 16 10l-3.500 3.500M16 10H8',
    theme: 'M10 3a7 7 0 1 0 0 14zM10 3a7 7 0 0 1 0 14',
    close: 'M5 5l10 10M15 5 5 15',
    up: 'M5 12l5-5 5 5', down: 'M5 8l5 5 5-5',
    plus: 'M10 4v12M4 10h12',
    copy: 'M7.500 7.500h9v9h-9zM12.500 7.500v-4h-9v9h4',
    warning: 'M10 3 2.500 16.500h15zM10 8v4M10 14.200v.3',
    check: 'M4 10.500 8 14.500 16 5.500',
    lock: 'M4.500 9h11v7.500h-11zM7 9V6.500a3 3 0 0 1 6 0V9',
    shield: 'M10 2.500 4 5v4.500c0 3.700 2.600 6.500 6 8 3.400-1.500 6-4.300 6-8V5zM7.500 10l2 2 3.500-4',
    // A signpost, and a stack of disks with an arrow into it.
    dns: 'M10 3v14M7 17h6M10 4.500h5l2 1.750-2 1.750h-5M10 9.500H5l-2 1.750L5 13h5',
    cache: 'M3.500 11.500h13v5h-13zM6 14h.01M9 14h5M10 2.500v6M7 6l3 3 3-3',
    // An access point on the ceiling, with its waves.
    controllers: 'M4 4h12M6.500 4a3.500 3 0 0 0 7 0M7 10.500a4.500 4.500 0 0 0 6 0M5 13a7.500 7.500 0 0 0 10 0',
    // A sheet, and an arrow down out of it.
    files: 'M5 2.500h7l3.500 3.500V17.500H5zM12 2.500V6h3.500M10 8.500v5.500M7.750 11.750 10 14l2.250-2.250',
    info: 'M10 2.800a7.200 7.200 0 1 0 0 14.400 7.200 7.200 0 0 0 0-14.400M10 9v5M10 6.300v.3',
    arrowDown: 'M10 4v12M5.500 11.500 10 16l4.500-4.500', arrowUp: 'M10 16V4M5.500 8.500 10 4l4.500 4.500',
  }
  export type IconName = keyof typeof shapes
</script>
<script lang="ts">
  let { name, size = 20 }: { name: IconName; size?: number } = $props()
</script>
<svg viewBox="0 0 20 20" width={size} height={size} fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" style="flex: none"><path d={shapes[name]} /></svg>
