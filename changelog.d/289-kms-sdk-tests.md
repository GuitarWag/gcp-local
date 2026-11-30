Added patch

The Python and TypeScript SDK-backed tests for kms crypto key versions landed.
Python uses google-cloud-kms and TypeScript uses @google-cloud/kms 6.3.0. The
tests cover create/list/get/patch state/destroy/restore plus asymmetricSign,
asymmetricDecrypt, getPublicKey, macSign and macVerify. Closes #289.
