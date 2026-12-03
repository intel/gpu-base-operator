
### Verify the image signature

```
cosign verify ${IMAGE_REPO}@${IMAGE_DIGEST} \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/${GITHUB_REPOSITORY}/\.github/workflows/'
```
