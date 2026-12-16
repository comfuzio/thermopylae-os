<script lang="ts">
  import Icon from './Icon.svelte'
  let { label, onclick }: { label: string; onclick: () => void } = $props()
</script>
<button class="button primary" {onclick}><Icon name="plus" size={16} />{label}</button>
