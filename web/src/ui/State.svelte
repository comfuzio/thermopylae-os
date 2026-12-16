<script lang="ts">
  import { t } from '../texts.ts'
  let { up, text }: { up: boolean | undefined; text?: string } = $props()
</script>
<span class="state"><span class="dot" class:up class:down={up === false}></span>{text ?? (up === undefined ? t.vpn.fresh : up ? t.dashboard.up : t.dashboard.down)}</span>
