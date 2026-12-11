**Hardware:** Intel(R) Xeon(R) Platinum 8370C CPU @ 2.80GHz, 4 threads, 15.6 GiB RAM  
**Server:** 0.40.22, **date:** 2026-12-11, **cases per run:** 105  
**Prompt:** v2 (9d865728ff30), **cases:** 8fa84c0de958

| Model | Setup | Clean JSON, 1st try | Valid, 1st try | Valid after retries | Intent correct | Arguments correct | Avg tries | Median s/case |
|---|---|---|---|---|---|---|---|---|
| llama3.2:3b | + schema + retries (up to 3) | 105/105 = 100% [96-100] | 98/105 = 93% [87-97] | 104/105 = 99% [95-100] | 98/105 = 93% [87-97] | 58/68 = 85% [75-92] | 1.11 | 4.1 |

Format: correct/total = percent [95% confidence interval for the true rate]. With this few cases the intervals are wide: two results whose intervals overlap cannot be ranked.
"Clean" means the first reply was exactly a JSON object of the right shape, with nothing around it. "Valid" also allows cutting off surrounding text, and requires the content checks to pass. "Arguments correct" counts only the cases that list expected arguments, and requires the right intent.

### llama3.2:3b, + schema + retries (up to 3)

- c10 "I finished replacing the gasket": intent update_task was right but an argument differed from the expected value
- c16 "what did I log yesterday?": expected list_tasks, got unknown
- c25 "give me the end of day report": intent daily_summary was right but an argument differed from the expected value
- c52 "start work on T-9": no valid reply after 3 attempt(s): update_task needs a status or a priority to change
- c70 "anything in progress?": intent list_tasks was right but an argument differed from the expected value
- c72 "what did we finish yesterday?": expected list_tasks, got daily_summary
- c75 "what's open at site 12?": intent list_tasks was right but an argument differed from the expected value
- c76 "everything logged this week": expected list_tasks, got daily_summary
- c85 "on the roof leak task write that the tarp is holding for now": expected add_note, got update_task
- c92 "write on T-14 that we ran out of sealant": expected add_note, got update_task
- c93 "how did today go?": expected daily_summary, got unknown
- c95 "end of day summary please": intent daily_summary was right but an argument differed from the expected value
