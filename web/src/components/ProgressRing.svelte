<script lang="ts">
  let { percent, title, decorative = false }: {
    percent?: number
    title?: string
    decorative?: boolean
  } = $props()
</script>

<span class="progress-ring" class:indeterminate={percent === undefined}
  style:--progress-ring-value={percent === undefined ? '28%' : `${percent}%`}
  {title} aria-hidden={decorative || undefined}>
  {#if percent !== undefined}{percent}%{/if}
</span>

<style>
  @property --progress-ring-value {
    syntax: '<percentage>';
    inherits: true;
    initial-value: 0%;
  }
  .progress-ring {
    position: relative;
    flex: none;
    display: inline-grid;
    place-items: center;
    inline-size: 1.75rem;
    block-size: 1.75rem;
    color: var(--bone);
    font-size: .5625rem;
    font-weight: 750;
    font-variant-numeric: tabular-nums;
    line-height: 1;
  }
  .progress-ring::before {
    position: absolute;
    inset: 0;
    content: '';
    border-radius: 50%;
    background: conic-gradient(var(--timeline) var(--progress-ring-value), var(--line) 0);
    mask: radial-gradient(farthest-side, transparent calc(100% - 2px), black 0);
  }
  @media (prefers-reduced-motion: no-preference) {
    .progress-ring { transition: --progress-ring-value .4s ease-out; }
    .progress-ring.indeterminate::before { animation: turn 1.1s linear infinite; }
  }
  @keyframes turn { to { transform: rotate(360deg); } }
</style>
