<script lang="ts">
  import { t } from '../texts.ts'
  import Capture from '../ui/Capture.svelte'
  import Finder from '../ui/Finder.svelte'
  import Page from '../ui/Page.svelte'
</script>
<Page title={t.tools.title} intro={t.tools.intro}><Finder /><Capture /></Page>
