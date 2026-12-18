<script lang="ts">
  import { netHue } from '../lib/format.ts'
  /** A network's name as a coloured tag. */
  let { name }: { name: string } = $props()
</script>
<span class="nettag n{netHue(name)}">{name}</span>
