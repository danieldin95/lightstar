SSHyClient.RSAKey = function(msg){
	msg.get_string();
	this.e = msg.get_mpint();
	this.n = msg.get_mpint();
};

SSHyClient.RSAKey.prototype = {
	/*	Turn a hash into a blob of data as large as the key's N, using
		PKCS1's "emsa-pkcs1-v1_5" encoding. The DigestInfo prefix identifies
		the hash function: SHA-1 for "ssh-rsa", SHA-256 for "rsa-sha2-256". */
	pkcs1imify : function(data, digestInfo) {
		var SHA1_DIGESTINFO = '\x30\x21\x30\x09\x06\x05\x2b\x0e\x03\x02\x1a\x05\x00\x04\x14';
		if (digestInfo === undefined) {
			digestInfo = SHA1_DIGESTINFO;
		}
		var filler = new Array(deflate_long(this.n, 0).length - digestInfo.length - data.length - 3 + 1).join('\xff');
		return '\x00\x01' + filler + '\x00' + digestInfo + data;
	},
	/* 	Compares data (hash H) with the SSH server's signature
		returns true if match, false otherwise.*/
	verify : function(data, SSHsig) {
		var algorithm = SSHsig.get_string();
		var digestInfo;
		var digest;
		if (algorithm === 'ssh-rsa') {
			// RFC 4253: RSASSA-PKCS1-v1_5 over SHA-1.
			digest = new SSHyClient.hash.SHA1(data).digest();
			digestInfo = undefined; // pkcs1imify defaults to the SHA-1 prefix.
		} else if (algorithm === 'rsa-sha2-256') {
			// RFC 8332: RSASSA-PKCS1-v1_5 over SHA-256.
			digest = new SSHyClient.hash.SHA256(data).digest();
			digestInfo = '\x30\x31\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x01\x05\x00\x04\x20';
		} else {
			return false;
		}
		var sigData = inflate_long(SSHsig.get_string(), true);
		var hashObj = inflate_long(this.pkcs1imify(digest, digestInfo), true);

	 	return sigData.modPow(this.e, this.n).equals(hashObj);
	},
};
