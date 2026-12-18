<script lang="ts">
  import { netHue } from '../lib/format.ts'
  /** A network name with a stable, theme-aware colour. */
  let { name }: { name: string } = $props()
</script>
<span class="nettag" style="--net-hue: {netHue(name)}" title={name}><span class="netname">{name}</span></span>
