**Hardware:** INTEL(R) XEON(R) PLATINUM 8573C, 4 threads, 15.6 GiB RAM  
**Server:** 0.40.26, **date:** 2026-12-27, **cases per run:** 105  
**Prompt:** v2 (9d865728ff30), **cases:** 8fa84c0de958

| Model | Setup | Clean JSON, 1st try | Valid, 1st try | Valid after retries | Intent correct | Arguments correct | Avg tries | Median s/case |
|---|---|---|---|---|---|---|---|---|
| llama3.2:3b | + schema + retries (up to 3) | 105/105 = 100% [96-100] | 98/105 = 93% [87-97] | 102/105 = 97% [92-99] | 96/105 = 91% [85-95] | 57/68 = 84% [73-91] | 1.11 | 4.1 |

Format: correct/total = percent [95% confidence interval for the true rate]. With this few cases the intervals are wide: two results whose intervals overlap cannot be ranked.
"Clean" means the first reply was exactly a JSON object of the right shape, with nothing around it. "Valid" also allows cutting off surrounding text, and requires the content checks to pass. "Arguments correct" counts only the cases that list expected arguments, and requires the right intent.

### llama3.2:3b, + schema + retries (up to 3)

- c10 "I finished replacing the gasket": intent update_task was right but an argument differed from the expected value
- c16 "what did I log yesterday?": expected list_tasks, got unknown
- c25 "give me the end of day report": intent daily_summary was right but an argument differed from the expected value
- c52 "start work on T-9": no valid reply after 3 attempt(s): update_task needs a status or a priority to change
- c56 "I am working on the roof leak now": no valid reply after 3 attempt(s): update_task needs a status or a priority to change
- c64 "done with the window repair": no valid reply after 3 attempt(s): update_task needs a status or a priority to change
- c70 "anything in progress?": intent list_tasks was right but an argument differed from the expected value
- c72 "what did we finish yesterday?": expected list_tasks, got daily_summary
- c76 "everything logged this week": expected list_tasks, got daily_summary
- c85 "on the roof leak task write that the tarp is holding for now": expected add_note, got update_task
- c92 "write on T-14 that we ran out of sealant": expected add_note, got update_task
- c93 "how did today go?": expected daily_summary, got unknown
- ...and 1 more (see the JSON report)
