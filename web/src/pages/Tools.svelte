<script lang="ts">
  import { t } from '../texts.ts'
  import Capture from '../ui/Capture.svelte'
  import Finder from '../ui/Finder.svelte'
  import Page from '../ui/Page.svelte'
  import Report from '../ui/Report.svelte'
  import SpeedServer from '../ui/SpeedServer.svelte'
  import Subnets from '../ui/Subnets.svelte'
</script>
<Page title={t.tools.title} intro={t.tools.intro}><Finder /><SpeedServer /><Subnets /><Capture /><Report /></Page>
