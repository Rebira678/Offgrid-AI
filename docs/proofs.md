# Formal Properties of Offgrid-AI's CRDT Merge

This note proves that the Last-Writer-Wins (LWW) register merge used in Offgrid-AI forms a **join-semilattice** (commutative, associative, and idempotent), which is the algebraic requirement for Strong Eventual Consistency.

## 1. State Space and Total Order

Each register state is a pair $s = (t, v) \in T \times V$, where:
- $T$ is the set of Hybrid Logical Clock (HLC) timestamps $(pt, lc, id)$ ordered lexicographically by $(pt, lc, id)$. Because device IDs $id$ are unique, $(T, \le_T)$ is a **strict total order** (antisymmetric, transitive, total).
- $V$ is the set of values, equipped with a deterministic tie-breaker $\le_V$ (lexicographical byte order) in case two states share the same timestamp.

Define the total order $\preceq$ on $S = T \times V$ by:
$$(t_1, v_1) \preceq (t_2, v_2) \iff (t_1 <_T t_2) \;\lor\; (t_1 = t_2 \land v_1 \le_V v_2)$$

Because both $\le_T$ and $\le_V$ are total orders, $\preceq$ is a **total order** on $S$:
- **Reflexive:** $x \preceq x$
- **Antisymmetric:** $x \preceq y \land y \preceq x \implies x = y$
- **Transitive:** $x \preceq y \land y \preceq z \implies x \preceq z$
- **Total:** $\forall x, y \in S,\; x \preceq y \lor y \preceq x$

## 2. Merge Operator

Define the merge operator $\sqcup : S \times S \to S$ as:
$$x \sqcup y = \begin{cases} y & \text{if } x \preceq y \\ x & \text{otherwise} \end{cases}$$

## 3. Proof of Join-Semilattice Laws

1. **Idempotence ($x \sqcup x = x$):**
   By reflexivity of $\preceq$, $x \preceq x$ holds for all $x \in S$. Thus $x \sqcup x = x$.

2. **Commutativity ($x \sqcup y = y \sqcup x$):**
   - If $x = y$, both sides equal $x$ by idempotence.
   - If $x \neq y$, by totality and antisymmetry of $\preceq$, exactly one of $x \preceq y$ or $y \preceq x$ holds.
     - If $x \preceq y$, then $x \sqcup y = y$ and $y \sqcup x = y$.
     - If $y \preceq x$, then $x \sqcup y = x$ and $y \sqcup x = x$.
   Hence $x \sqcup y = y \sqcup x$.

3. **Associativity ($(x \sqcup y) \sqcup z = x \sqcup (y \sqcup z)$):**
   Because $\preceq$ is a total order, $\{x, y, z\}$ has a unique maximum $m \in \{x, y, z\}$ under $\preceq$.
   - On the left, $x \sqcup y = \max_\preceq(x, y)$, so $(x \sqcup y) \sqcup z = \max_\preceq(\max_\preceq(x, y), z) = m$.
   - On the right, $y \sqcup z = \max_\preceq(y, z)$, so $x \sqcup (y \sqcup z) = \max_\preceq(x, \max_\preceq(y, z)) = m$.
   Hence $(x \sqcup y) \sqcup z = x \sqcup (y \sqcup z)$.

## 4. Conclusion

$(S, \sqcup)$ is a bounded-free **join-semilattice**. By Shapiro et al. (2011), any state-based CRDT whose merge is a join-semilattice and whose updates are inflationary ($x \preceq f(x)$) achieves **Strong Eventual Consistency** (SEC): any two replicas that have received the same set of updates converge to the same state, regardless of message order or duplication.
