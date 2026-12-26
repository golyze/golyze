<script setup lang="ts">
import SiteIcon from './SiteIcon.vue';

// The widths of the bars that stand for the list of sessions.
const older = [100, 108, 92, 84, 104];
</script>

<!-- golyze printed the finding and the last line of the run. The steps appear
     one after the other; start.css holds their times. -->
<template>
  <div class="window">
    <div class="sessions" aria-hidden="true">
      <div class="lights"><i></i><i></i><i></i></div>
      <div class="bar"><u class="square"></u><u style="width: 74px"></u></div>
      <div class="bar"><u class="square"></u><u style="width: 44px"></u></div>
      <div class="bar title"><u style="width: 48px"></u></div>
      <div class="bar"><u class="square"></u><u style="width: 34px"></u></div>
      <div class="bar"><u class="square"></u><u style="width: 42px"></u></div>
      <div class="bar title"><u style="width: 44px"></u></div>
      <div class="bar current"><u style="width: 116px"></u><u class="age"></u></div>
      <div v-for="width in older" :key="width" class="bar">
        <u :style="{ width: `${width}px` }"></u><u class="age"></u>
      </div>
    </div>
    <div class="session">
      <div class="heading">
        <span class="lights" aria-hidden="true"><i></i><i></i><i></i></span>Reject expired sessions
      </div>
      <div class="steps">
        <p class="request">Expired sessions still work. Get should reject them.</p>
        <p>Get never checks Expires. I’ll add that.</p>
        <p class="done">
          Edited session/store.go <span><em class="plus">+1</em> <em class="minus">−1</em></span>
        </p>
        <div class="card">
          <p class="name">golyze run --new <span class="minus">Failed</span></p>
          <div class="output">
            <p class="minus">session/store.go:38:12: error: use Clock instead of time.Now (local/clock)</p>
            <p>golyze: fail: 1 error in 3 packages; new since origin/main (4 existing not shown)</p>
          </div>
        </div>
        <p>The store already has a clock, so I’ll use that.</p>
        <div class="card">
          <p class="name">
            session/store.go <span><em class="plus">+1</em> <em class="minus">−1</em></span>
          </p>
          <div class="diff">
            <p><i>37</i><b></b><code>v, ok := s.byID[id]</code></p>
            <p class="minus">
              <i>38</i><b>−</b><code>if !ok || <mark>time.Now()</mark>.After(v.Expires) {</code>
            </p>
            <p class="plus">
              <i>38</i><b>+</b><code>if !ok || <mark>s.clock.Now()</mark>.After(v.Expires) {</code>
            </p>
            <p><i>39</i><b></b><code>&nbsp;&nbsp;&nbsp;&nbsp;return Session{}, ErrNotFound</code></p>
            <p><i>40</i><b></b><code>}</code></p>
          </div>
        </div>
        <p class="done">Ran golyze run --new and go test ./session <span class="plus">Passed</span></p>
        <p>
          Get now returns <code>ErrNotFound</code> for expired sessions. The tests pass, and golyze finds nothing new.
        </p>
      </div>
      <div class="follow-up" aria-hidden="true">
        Add a follow-up<i><SiteIcon name="send" /></i>
      </div>
    </div>
  </div>
</template>
