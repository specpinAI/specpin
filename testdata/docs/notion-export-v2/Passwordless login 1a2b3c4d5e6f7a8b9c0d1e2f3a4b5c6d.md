Owner: Aashish
Status: In Review

# Passwordless login

Customers forget passwords & that's costly. See the [support dashboard](https://example.com/dashboard) for ticket volume, and [Terms &amp; limits](https://example.com/terms) for the fine print.

## Outcomes

- A customer can sign in with only their phone number and a **6-digit code**.
- Codes expire **5 minutes** after they are sent.
  - Expired codes return a "code expired" error.
- A code can be used once.
- After **5 wrong codes**, the account is locked for 15 minutes.
- A locked customer gets an SMS telling them when they can try again.

<aside>
💡 Codes are never written to logs or analytics.
</aside>

<details>
<summary>Rate limiting details</summary>

| Limit | Value | Notes |
|---|---|---|
| Codes per phone | 1 / 30s | Same number |
| Max attempts | 5 | Before lock |
| Lock duration | 15 min | Then resets |

</details>

## Not in this release

- Email codes. We'll look at them next quarter.
